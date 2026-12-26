package main

// Addresses. The client side (this process, the cores, the load) is the
// namespace `bench run` was started in; the upstream side is a second one,
// reached over a veth pair (192.0.2.0/30). The server and the origin are
// TEST-NET-3 addresses behind the client's default route, not on its
// connected subnet: TUN mode leaves connected subnets alone (as on a LAN),
// and no core treats these addresses as private and sends them DIRECT.
const (
	clientIP   = "192.0.2.1"   // bc0, client side
	gatewayIP  = "192.0.2.2"   // bu0, upstream side
	serverIP   = "203.0.113.2" // the proxy server
	originIP   = "203.0.113.3" // iperf3, HTTP, echo and the REALITY target
	originHost = "origin.bench.test"
	ssPort     = 8388
	vlessPort  = 8443
	httpPort   = 8080
	echoPort   = 7007
	bannerPort = 2222 // speaks first, as SSH and SMTP servers do
	tlsPort    = 9443
	iperfPort  = 5201
	mixedPort  = 17890 // every core's mixed (HTTP + SOCKS5) port
	fwdPort    = 15201 // the SOCKS forwarder iperf3 talks to
	ctlPort    = 19090 // mihomo's controller, for reloads
)
