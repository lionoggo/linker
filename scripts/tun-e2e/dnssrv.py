"""Tiny DNS fixture. With arguments, listen on that port and return the supplied A record."""
import socket, struct, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.bind(("127.0.0.1", int(sys.argv[1]) if len(sys.argv) > 1 else 5353))
while True:
    q, addr = s.recvfrom(2048)
    i, labels = 12, []
    while q[i]:
        labels.append(q[i + 1:i + 1 + q[i]].decode()); i += q[i] + 1
    qtype = struct.unpack(">H", q[i + 1:i + 3])[0]
    end = i + 5
    name = ".".join(labels).lower()
    ip = sys.argv[2] if len(sys.argv) > 2 else ("127.0.0.1" if name.endswith("real.test") else "10.9.9.9")
    hdr = q[:2] + struct.pack(">HHHHH", 0x8180, 1, 1 if qtype == 1 else 0, 0, 0)
    ans = b""
    if qtype == 1:
        ans = b"\xc0\x0c" + struct.pack(">HHIH", 1, 1, 60, 4) + socket.inet_aton(ip)
    s.sendto(hdr + q[12:end] + ans, addr)
