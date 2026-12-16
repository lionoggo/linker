"""Wire-level fixtures only; no service imports, files or network access."""
import struct
import unittest

import dnswire


def name_wire(name):
    labels = name.split(b".") if isinstance(name, bytes) else name.encode("ascii").split(b".")
    return b"".join(bytes((len(label),)) + label for label in labels if label) + b"\0"


def question_wire(name="example.test", qtype=1, qclass=1):
    return name_wire(name) + struct.pack("!HH", qtype, qclass)


def record_wire(rtype, data, owner=b"\xc0\x0c", rclass=1, ttl=60):
    return owner + struct.pack("!HHIH", rtype, rclass, ttl, len(data)) + data


def query_wire(name="example.test", qtype=1, qclass=1, flags=0x0110,
               ident=123, udp_size=None, options=b"", opt_ttl=0x8000):
    extra = b"" if udp_size is None else record_wire(
        41, options, owner=b"\0", rclass=udp_size, ttl=opt_ttl)
    return (struct.pack("!6H", ident, flags, 1, 0, 0, bool(extra)) +
            question_wire(name, qtype, qclass) + extra)


def response_wire(name="example.test", qtype=1, qclass=1, flags=0x8190,
                  ident=123, answers=(), authority=(), additional=()):
    return (struct.pack("!6H", ident, flags, 1, len(answers), len(authority), len(additional)) +
            question_wire(name, qtype, qclass) +
            b"".join((*answers, *authority, *additional)))


class DNSWireTests(unittest.TestCase):
    def test_compressed_answer_and_rdata_names(self):
        packet = response_wire(answers=(
            record_wire(5, b"\x03www\xc0\x0c"),
            record_wire(1, b"\x01\x02\x03\x04"),
        ))
        response = dnswire.validate_response(dnswire.parse_query(query_wire()), packet)
        self.assertEqual(len(response.answers), 2)
        self.assertEqual(response.answers[0].name, (b"example", b"test"))

    def test_prior_pointer_chain_is_valid_and_bounded(self):
        records, offset, previous = [], 12 + len(question_wire()), 12
        for _ in range(1000):
            record = record_wire(65280, b"", owner=struct.pack("!H", 0xc000 | previous))
            records.append(record)
            previous, offset = offset, offset + len(record)
        response = dnswire.parse_message(response_wire(answers=records))
        self.assertEqual(len(response.answers), 1000)
        self.assertEqual(response.answers[-1].name, (b"example", b"test"))

    def test_common_structured_records_are_valid(self):
        records = (
            record_wire(15, b"\0\1\xc0\x0c"),
            record_wire(6, b"\xc0\x0c\xc0\x0c" + b"\0" * 20),
            record_wire(33, b"\0" * 6 + name_wire("target.test")),
            record_wire(35, b"\0" * 4 + b"\x01s\x01x\0" + name_wire("target.test")),
            record_wire(46, b"\0" * 18 + name_wire("signer.test") + b"\xc0\xffsignature"),
            record_wire(47, name_wire("next.test") + b"\0\1\x40"),
            record_wire(65, b"\0\1\0" + struct.pack("!HH", 3, 2) + b"\1\xbb"),
        )
        self.assertEqual(len(dnswire.parse_message(response_wire(answers=records)).answers), len(records))

    def test_case_insensitive_question_identity(self):
        query = dnswire.parse_query(query_wire(name="Example.TEST"))
        dnswire.validate_response(query, response_wire())

    def test_response_identity_mismatches(self):
        query = dnswire.parse_query(query_wire())
        for values in ({"name": "different.test"}, {"qtype": 28}, {"qclass": 3},
                       {"ident": 124}, {"flags": 0x8990}, {"flags": 0x0190}):
            with self.subTest(values=values), self.assertRaises(dnswire.DNSWireError):
                dnswire.validate_response(query, response_wire(**values))
        packet = struct.pack("!6H", 123, 0x8190, 0, 0, 0, 0)
        with self.assertRaises(dnswire.DNSWireError):
            dnswire.validate_response(query, packet)

    def test_opcode_is_preserved_and_matched(self):
        query = dnswire.parse_query(query_wire(flags=0x2910))
        response = dnswire.parse_message(dnswire.servfail(query))
        self.assertEqual(response.opcode, query.opcode)
        self.assertEqual(response.flags & 15, 2)
        dnswire.validate_response(query, dnswire.servfail(query))

    def test_invalid_query_headers(self):
        packets = [b"", b"x" * 11, b"x" * 65536,
                   struct.pack("!6H", 123, 0x100, 1, 0, 0, 0),
                   struct.pack("!6H", 123, 0x100, 0, 0, 0, 0),
                   response_wire()]
        packets.append(struct.pack("!6H", 123, 0x100, 2, 0, 0, 0) +
                       question_wire() + question_wire("second.test"))
        for packet in packets:
            with self.subTest(packet=packet[:12]), self.assertRaises(dnswire.DNSWireError):
                dnswire.parse_query(packet)

    def test_invalid_labels_and_compression_pointers(self):
        header = struct.pack("!6H", 123, 0x100, 1, 0, 0, 0)
        for name in (b"\xc0", b"\xc0\x0c", b"\xc0\x00", b"\xc0\xff",
                     b"\x40", b"\x80", b"\x03ab"):
            with self.subTest(name=name), self.assertRaises(dnswire.DNSWireError):
                dnswire.parse_message(header + name)
        # A backward pointer into the interior of a label or into QTYPE is invalid.
        for target in (13, 26):
            packet = response_wire(answers=(
                record_wire(1, b"\x01\x02\x03\x04", owner=struct.pack("!H", 0xc000 | target)),))
            with self.subTest(target=target), self.assertRaises(dnswire.DNSWireError):
                dnswire.parse_message(packet)

    def test_expanded_name_limit(self):
        labels = tuple(b"a" * 63 for _ in range(4))
        header = struct.pack("!6H", 123, 0x100, 1, 0, 0, 0)
        packet = header + b"".join(bytes((63,)) + label for label in labels) + b"\0\0\1\0\1"
        with self.assertRaises(dnswire.DNSWireError):
            dnswire.parse_message(packet)

    def test_rr_and_embedded_pointer_bounds(self):
        for packet in (
            response_wire(answers=(b"\xc0\x0c",)),
            response_wire(answers=(record_wire(1, b"\x01\x02\x03"),)),
            response_wire(answers=(record_wire(28, b"\0" * 15),)),
            response_wire(answers=(record_wire(5, b"\xc0"),)),
            response_wire(answers=(record_wire(5, b"\xc0\x0d"),)),
            response_wire(answers=(record_wire(15, b"\0\1\xc0"),)),
            response_wire(answers=(record_wire(6, b"\xc0\x0c\xc0\x0c" + b"\0" * 19),)),
            response_wire(answers=(record_wire(16, b"\x04abc"),)),
            response_wire(answers=(record_wire(33, b"\0" * 6 + b"\xc0\x0d"),)),
            response_wire(answers=(record_wire(35, b"\0" * 4 + b"\x04abc"),)),
            response_wire(answers=(record_wire(46, b"\0" * 18 + b"\xc0\x0c"),)),
            response_wire(answers=(record_wire(47, b"\xc0\x0d\0"),)),
            response_wire(answers=(record_wire(65, b"\0\1\0\0\1\0\4abc"),)),
        ):
            with self.subTest(packet=packet), self.assertRaises(dnswire.DNSWireError):
                dnswire.parse_message(packet)
        complete = response_wire(answers=(record_wire(1, b"\1\2\3\4"),))
        with self.assertRaises(dnswire.DNSWireError):
            dnswire.parse_message(complete[:-1])
        with self.assertRaises(dnswire.DNSWireError):
            dnswire.parse_message(complete + b"trailing")

    def test_unknown_rdata_remains_opaque(self):
        packet = response_wire(answers=(record_wire(65280, b"\xc0\xffarbitrary"),))
        self.assertEqual(dnswire.parse_message(packet).answers[0].data, b"\xc0\xffarbitrary")

    def test_edns_validation(self):
        valid = query_wire(udp_size=1232, options=struct.pack("!HH", 12, 3) + b"abc")
        self.assertEqual(dnswire.parse_query(valid).opt.rclass, 1232)
        malformed = [
            query_wire(udp_size=1232, options=b"\0"),
            query_wire(udp_size=1232, options=struct.pack("!HH", 12, 4) + b"abc"),
            response_wire(answers=(record_wire(41, b"", owner=b"\0"),)),
            response_wire(additional=(record_wire(41, b""),)),
            response_wire(additional=(record_wire(41, b"", owner=b"\0"),
                                      record_wire(41, b"", owner=b"\0"))),
        ]
        for packet in malformed:
            with self.subTest(packet=packet), self.assertRaises(dnswire.DNSWireError):
                dnswire.parse_message(packet)

    def test_servfail_rebuilds_question_and_opt(self):
        query = dnswire.parse_query(query_wire(
            name="Example.TEST", udp_size=4096,
            options=struct.pack("!HH", 12, 3) + b"abc", opt_ttl=0x01018000))
        packet = dnswire.servfail(query)
        response = dnswire.validate_response(query, packet)
        self.assertEqual(response.flags & 15, 2)
        self.assertEqual(response.flags & 0x0110, query.flags & 0x0110)
        self.assertEqual(response.questions, query.questions)
        self.assertFalse(response.answers)
        self.assertFalse(response.authority)
        self.assertEqual(response.opt.rclass, 1232)
        self.assertEqual(response.opt.ttl, 0x8000)
        self.assertEqual(response.opt.data, b"")
        self.assertNotIn(b"abc", packet)

    def test_servfail_does_not_copy_other_sections(self):
        question = question_wire()
        packet = (struct.pack("!6H", 123, 0x100, 1, 1, 1, 1) + question +
                  record_wire(1, b"\1\2\3\4") * 3)
        result = dnswire.parse_message(dnswire.servfail(dnswire.parse_query(packet)))
        self.assertEqual((result.answers, result.authority, result.additional), ((), (), ()))

    def test_udp_budget_negotiation(self):
        for advertised, expected in ((None, 512), (0, 512), (128, 512),
                                     (512, 512), (900, 900), (4096, 1232), (65535, 1232)):
            with self.subTest(advertised=advertised):
                query = dnswire.parse_query(query_wire(udp_size=advertised))
                self.assertEqual(dnswire.udp_payload_size(query), expected)
        for maximum in (511, 65508):
            with self.assertRaises(ValueError):
                dnswire.udp_payload_size(dnswire.parse_query(query_wire()), maximum)

    def test_udp_boundary_and_tcp_full_response(self):
        for advertised, limit in ((None, 512), (1232, 1232), (4096, 1232)):
            query = dnswire.parse_query(query_wire(udp_size=advertised))
            for size in (limit - 1, limit, limit + 1, 2000):
                base = response_wire(answers=(record_wire(65280, b""),))
                packet = response_wire(flags=0x81b0, answers=(
                    record_wire(65280, b"x" * (size - len(base))),))
                self.assertEqual(len(packet), size)
                with self.subTest(advertised=advertised, size=size):
                    udp = dnswire.udp_response(query, packet)
                    response = dnswire.validate_response(query, udp)
                    if size <= limit:
                        self.assertEqual(udp, packet)
                    else:
                        self.assertLessEqual(len(udp), limit)
                        self.assertTrue(response.flags & 0x0200)
                        self.assertFalse(response.flags & 0x0020)
                        self.assertFalse(response.answers)
                    # Validation does not truncate the original TCP body.
                    dnswire.validate_response(query, packet)
                    self.assertEqual(len(packet), size)

    def test_udp_tc_rebuilds_opt_without_dangling_options(self):
        query = dnswire.parse_query(query_wire(udp_size=1232))
        packet = response_wire(answers=(record_wire(65280, b"x" * 2000),),
                               additional=(record_wire(41, b"", owner=b"\0",
                                                       rclass=4096, ttl=0x02008000),))
        result = dnswire.validate_response(query, dnswire.udp_response(query, packet))
        self.assertEqual(result.opt.rclass, 1232)
        self.assertEqual(result.opt.ttl, 0x02008000)
        self.assertTrue(result.flags & 0x0200)


if __name__ == "__main__":
    unittest.main()
