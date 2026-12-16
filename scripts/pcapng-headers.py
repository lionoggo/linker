"""Stream pcapng, retaining metadata and at most 128 bytes after link headers."""
import argparse
import struct
import sys


def read_exact(stream, size):
    data = stream.read(size)
    if len(data) != size:
        raise ValueError("incomplete pcapng block")
    return data


def link_header(packet, linktype):
    if linktype in (12, 101):  # DLT_RAW / LINKTYPE_RAW
        return 0
    if linktype in (0, 108):  # NULL / LOOP
        return 4
    if linktype == 1:  # Ethernet, including VLAN headers
        offset = 14
        while len(packet) >= offset and packet[offset - 2:offset] in (b"\x81\x00", b"\x88\xa8"):
            offset += 4
        return offset
    if linktype == 258:  # Apple PKTAP header, followed by its stated link type
        if len(packet) < 12:
            raise ValueError("short PKTAP header")
        length, _, inner = struct.unpack_from("<III", packet)
        if not 12 <= length <= len(packet):
            raise ValueError("invalid PKTAP header length")
        return length + link_header(packet[length:], inner)
    raise ValueError("unsupported pcapng link type")


def truncate(source, dest, limit=128):
    endian = "<"
    interfaces = []
    packets = 0
    max_payload = 0
    while True:
        header = source.read(8)
        if not header:
            break
        if len(header) != 8:
            raise ValueError("incomplete pcapng header")
        if header[:4] == b"\x0a\x0d\x0d\x0a":
            magic = read_exact(source, 4)
            endian = "<" if magic == b"\x4d\x3c\x2b\x1a" else ">"
            if magic not in (b"\x4d\x3c\x2b\x1a", b"\x1a\x2b\x3c\x4d"):
                raise ValueError("invalid pcapng byte order")
            size = struct.unpack(endian + "I", header[4:])[0]
            if not 28 <= size <= 1048576 or size % 4:
                raise ValueError("invalid pcapng section size")
            block = header + magic + read_exact(source, size - 12)
            interfaces = []
        else:
            typ, size = struct.unpack(endian + "II", header)
            if not 12 <= size <= 1048576 or size % 4:
                raise ValueError("invalid pcapng block size")
            block = header + read_exact(source, size - 8)
        if struct.unpack(endian + "I", block[-4:])[0] != size:
            raise ValueError("pcapng length mismatch")
        typ = struct.unpack(endian + "I", block[:4])[0]
        body = block[8:-4]
        if typ == 1:
            if len(body) < 8:
                raise ValueError("short interface block")
            interfaces.append(struct.unpack_from(endian + "H", body)[0])
        elif typ == 6:
            if len(body) < 20:
                raise ValueError("short packet block")
            interface, _, _, captured, original = struct.unpack_from(endian + "IIIII", body)
            if interface >= len(interfaces) or 20 + ((captured + 3) & ~3) > len(body):
                raise ValueError("invalid packet block")
            packet = body[20:20 + captured]
            offset = link_header(packet, interfaces[interface])
            kept = packet[:min(captured, offset + limit)]
            options = body[20 + ((captured + 3) & ~3):]
            body = body[:12] + struct.pack(endian + "II", len(kept), original)
            body += kept + b"\0" * (-len(kept) % 4) + options
            size = len(body) + 12
            block = struct.pack(endian + "II", typ, size) + body + struct.pack(endian + "I", size)
            packets += 1
            max_payload = max(max_payload, max(0, len(kept) - offset))
        elif typ in (2, 3):
            # Do not silently preserve an unsupported legacy packet body.
            raise ValueError("legacy pcapng packet block is unsupported")
        dest.write(block)
        dest.flush()
    return {"packets": packets, "max_bytes_after_link_header": max_payload}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--input")
    parser.add_argument("--output")
    args = parser.parse_args()
    source = open(args.input, "rb") if args.input else sys.stdin.buffer
    dest = open(args.output, "wb") if args.output else sys.stdout.buffer
    try:
        result = truncate(source, dest)
        print(result, file=sys.stderr)
    finally:
        if args.input:
            source.close()
        if args.output:
            dest.close()
