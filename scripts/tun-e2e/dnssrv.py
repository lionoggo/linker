"""Tiny DNS server on 127.0.0.1:5353: *.real.test -> 127.0.0.1, others -> 10.9.9.9 (A only).

Optional arguments: the address and port to listen on, the suffix and the
address it answers (vpn.sh: 10.16.1.53 53 corp.test 10.16.1.2). An empty
suffix matches every name (run.sh: 127.0.0.1 5354 "" 203.0.113.7)."""
import socket, struct, sys
host, port, suffix, answer = (sys.argv[1:] + ["127.0.0.1", "5353", "real.test", "127.0.0.1"][len(sys.argv) - 1:])[:4]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.bind((host, int(port)))
while True:
    q, addr = s.recvfrom(2048)
    i, labels = 12, []
    while q[i]:
        labels.append(q[i + 1:i + 1 + q[i]].decode()); i += q[i] + 1
    qtype = struct.unpack(">H", q[i + 1:i + 3])[0]
    end = i + 5
    name = ".".join(labels).lower()
    ip = answer if name.endswith(suffix) else "10.9.9.9"
    hdr = q[:2] + struct.pack(">HHHHH", 0x8180, 1, 1 if qtype == 1 else 0, 0, 0)
    ans = b""
    if qtype == 1:
        ans = b"\xc0\x0c" + struct.pack(">HHIH", 1, 1, 60, 4) + socket.inet_aton(ip)
    s.sendto(hdr + q[12:end] + ans, addr)
