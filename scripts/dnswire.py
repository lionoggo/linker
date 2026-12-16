"""Bounded DNS wire parsing and response construction using only the stdlib.

Unknown RR RDATA is opaque. Its enclosing length and owner name are validated;
common name-bearing RDATA is parsed to validate embedded compression pointers.
Names are tuples of raw labels, preserving spelling when reserialized.
"""
from dataclasses import dataclass
import struct


class DNSWireError(ValueError):
    """The message cannot be safely interpreted as DNS wire data."""


@dataclass(frozen=True)
class Question:
    name: tuple
    qtype: int
    qclass: int

    def identity(self):
        return tuple(label.lower() for label in self.name), self.qtype, self.qclass


@dataclass(frozen=True)
class Record:
    name: tuple
    rtype: int
    rclass: int
    ttl: int
    data: bytes


@dataclass(frozen=True)
class Message:
    ident: int
    flags: int
    questions: tuple
    answers: tuple
    authority: tuple
    additional: tuple

    @property
    def opcode(self):
        return (self.flags >> 11) & 15

    @property
    def opt(self):
        return next((rr for rr in self.additional if rr.rtype == 41), None)


class _Parser:
    def __init__(self, packet):
        self.packet = packet
        self.names = {}

    def name(self, offset, end=None):
        end = len(self.packet) if end is None else end
        labels, positions = [], []
        cursor = offset
        expanded = 1
        while True:
            if cursor >= end:
                raise DNSWireError("truncated DNS name")
            positions.append((cursor, len(labels)))
            length = self.packet[cursor]
            if length & 0xc0 == 0xc0:
                if cursor + 2 > end:
                    raise DNSWireError("truncated compression pointer")
                target = ((length & 63) << 8) | self.packet[cursor + 1]
                # Only a previously completed name boundary can be referenced.
                # Cached suffixes avoid quadratic work on long pointer chains.
                suffix = self.names.get(target)
                if target >= cursor or suffix is None:
                    raise DNSWireError("compression pointer is not a prior name boundary")
                expanded += sum(len(label) + 1 for label in suffix)
                if expanded > 255:
                    raise DNSWireError("expanded DNS name exceeds 255 bytes")
                labels.extend(suffix)
                cursor += 2
                break
            if length & 0xc0:
                raise DNSWireError("unsupported DNS label encoding")
            cursor += 1
            if length == 0:
                break
            if cursor + length > end:
                raise DNSWireError("truncated DNS label")
            expanded += length + 1
            if expanded > 255:
                raise DNSWireError("expanded DNS name exceeds 255 bytes")
            labels.append(self.packet[cursor:cursor + length])
            cursor += length
        labels = tuple(labels)
        for position, index in positions:
            self.names[position] = labels[index:]
        return labels, cursor

    def rdata(self, rtype, start, end):
        # Validate structured names only where the RR format defines them.
        one_name = {2, 3, 4, 5, 7, 8, 9, 12, 39}
        preference_name = {15, 18, 21, 36, 107}
        offset = start
        if rtype in one_name:
            _, offset = self.name(offset, end)
        elif rtype in preference_name or rtype == 33:
            offset += 6 if rtype == 33 else 2
            _, offset = self.name(offset, end)
        elif rtype in (6, 14, 17, 26):
            offset += 2 if rtype == 26 else 0
            _, offset = self.name(offset, end)
            _, offset = self.name(offset, end)
            offset += 20 if rtype == 6 else 0
        elif rtype == 35:  # NAPTR: order, preference, three strings, replacement.
            offset += 4
            for _ in range(3):
                if offset >= end:
                    raise DNSWireError("truncated NAPTR string")
                offset += 1 + self.packet[offset]
                if offset > end:
                    raise DNSWireError("truncated NAPTR string")
            _, offset = self.name(offset, end)
        elif rtype in (24, 46):  # SIG / RRSIG followed by opaque signature.
            _, offset = self.name(start + 18, end)
            if offset >= end:
                raise DNSWireError("missing DNS signature")
            return
        elif rtype in (30, 47):  # NXT / NSEC next name followed by a bitmap.
            _, offset = self.name(start, end)
            if offset >= end:
                raise DNSWireError("missing DNS bitmap")
            return
        elif rtype in (64, 65):  # SVCB / HTTPS target and length-delimited parameters.
            _, offset = self.name(start + 2, end)
            previous = -1
            while offset < end:
                if offset + 4 > end:
                    raise DNSWireError("truncated SVCB parameter")
                key, size = struct.unpack_from("!HH", self.packet, offset)
                if key <= previous:
                    raise DNSWireError("unordered SVCB parameters")
                previous = key
                offset += 4 + size
        elif rtype in (16, 99):  # TXT / SPF character strings.
            if offset == end:
                raise DNSWireError("missing DNS character string")
            while offset < end:
                offset += 1 + self.packet[offset]
        elif rtype == 41:
            while offset < end:
                if offset + 4 > end:
                    raise DNSWireError("truncated EDNS option")
                _, size = struct.unpack_from("!HH", self.packet, offset)
                offset += 4 + size
        elif rtype in (1, 28):
            offset += 4 if rtype == 1 else 16
        else:
            return
        if offset != end:
            raise DNSWireError("invalid DNS RDATA length")

    def records(self, offset, count, additional=False):
        records = []
        for _ in range(count):
            name, offset = self.name(offset)
            if offset + 10 > len(self.packet):
                raise DNSWireError("truncated resource record")
            rtype, rclass, ttl, size = struct.unpack_from("!HHIH", self.packet, offset)
            offset += 10
            end = offset + size
            if end > len(self.packet):
                raise DNSWireError("resource record exceeds message")
            if rtype == 41 and (not additional or name):
                raise DNSWireError("OPT must have a root owner in the additional section")
            self.rdata(rtype, offset, end)
            records.append(Record(name, rtype, rclass, ttl, self.packet[offset:end]))
            offset = end
        return tuple(records), offset


def parse_message(packet):
    if not isinstance(packet, bytes) or not 12 <= len(packet) <= 65535:
        raise DNSWireError("invalid DNS message size")
    ident, flags, qd, an, ns, ar = struct.unpack_from("!6H", packet)
    parser = _Parser(packet)
    questions, offset = [], 12
    for _ in range(qd):
        name, offset = parser.name(offset)
        if offset + 4 > len(packet):
            raise DNSWireError("truncated DNS question")
        qtype, qclass = struct.unpack_from("!HH", packet, offset)
        questions.append(Question(name, qtype, qclass))
        offset += 4
    answers, offset = parser.records(offset, an)
    authority, offset = parser.records(offset, ns)
    additional, offset = parser.records(offset, ar, additional=True)
    if offset != len(packet):
        raise DNSWireError("unaccounted bytes after DNS records")
    if sum(rr.rtype == 41 for rr in additional) > 1:
        raise DNSWireError("multiple EDNS OPT records")
    return Message(ident, flags, tuple(questions), answers, authority, additional)


def parse_query(packet):
    message = parse_message(packet)
    if message.flags & 0x8000 or len(message.questions) != 1:
        raise DNSWireError("expected a query with one question")
    return message


def validate_response(query, packet):
    response = parse_message(packet)
    if (not response.flags & 0x8000 or response.ident != query.ident or
            response.opcode != query.opcode or
            tuple(q.identity() for q in response.questions) !=
            tuple(q.identity() for q in query.questions)):
        raise DNSWireError("DNS response does not match its query")
    return response


def _question_wire(question):
    return (b"".join(bytes((len(label),)) + label for label in question.name) + b"\0" +
            struct.pack("!HH", question.qtype, question.qclass))


def udp_payload_size(query, maximum=1232):
    if not 512 <= maximum <= 65507:
        raise ValueError("UDP maximum must be between 512 and 65507")
    advertised = query.opt.rclass if query.opt is not None else 512
    return min(max(512, advertised), maximum)


def _minimal_response(query, flags, opt=None, limit=1232):
    question = b"".join(_question_wire(q) for q in query.questions)
    extra = b""
    if opt is not None:
        # Keep negotiated flags/version/extended RCODE, but never copy query
        # options or any compression pointers into the reconstructed message.
        extra = b"\0" + struct.pack("!HHIH", 41, limit, opt.ttl, 0)
    return struct.pack("!6H", query.ident, flags, len(query.questions), 0, 0,
                       int(bool(extra))) + question + extra


def servfail(query):
    flags = (query.flags & 0x7910) | 0x8082  # Opcode, RD, CD; QR, RA, SERVFAIL.
    opt = query.opt
    if opt is not None:
        opt = Record((), 41, opt.rclass, opt.ttl & 0x8000, b"")
    return _minimal_response(query, flags, opt, udp_payload_size(query))


def udp_response(query, packet, maximum=1232):
    response = validate_response(query, packet)
    limit = udp_payload_size(query, maximum)
    if len(packet) <= limit:
        return packet
    # Empty answer/authority sections avoid dangling compression references.
    flags = (response.flags | 0x0200) & ~0x0020  # TC; no AD on the truncated data.
    return _minimal_response(query, flags, response.opt, limit)
