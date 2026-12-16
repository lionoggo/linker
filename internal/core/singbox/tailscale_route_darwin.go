package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

var tailscaleRouteSequence atomic.Uint32

func tailscaleRouteInterface(ctx context.Context, target netip.Addr) (*net.Interface, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target = target.Unmap()
	if !target.IsValid() {
		return nil, errors.New("invalid Tailscale route target")
	}
	fd, err := unix.Socket(unix.AF_ROUTE, unix.SOCK_RAW, unix.AF_UNSPEC)
	if err != nil {
		return nil, errors.New("Tailscale route socket unavailable")
	}
	defer unix.Close(fd)
	unix.CloseOnExec(fd)
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, errors.New("Tailscale route socket setup failed")
	}
	var address route.Addr
	if target.Is4() {
		address = &route.Inet4Addr{IP: target.As4()}
	} else {
		address = &route.Inet6Addr{IP: target.As16()}
	}
	request := &route.RouteMessage{
		Version: syscall.RTM_VERSION, Type: unix.RTM_GET,
		ID: uintptr(os.Getpid()), Seq: int(tailscaleRouteSequence.Add(1) & 0x7fffffff),
		Addrs: []route.Addr{unix.RTAX_DST: address, unix.RTAX_IFP: &route.LinkAddr{}},
	}
	packet, err := request.Marshal()
	if err != nil {
		return nil, errors.New("Tailscale route query encoding failed")
	}
	if count, err := unix.Write(fd, packet); err != nil || count != len(packet) {
		return nil, errors.New("Tailscale route query failed")
	}
	deadline := time.Now().Add(time.Second)
	if caller, ok := ctx.Deadline(); ok && caller.Before(deadline) {
		deadline = caller
	}
	buffer := make([]byte, 8192)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, errors.New("Tailscale route query timed out")
		}
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		count, err := unix.Poll(poll, 20)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || poll[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return nil, errors.New("Tailscale route socket read failed")
		}
		if count == 0 {
			continue
		}
		count, err = unix.Read(fd, buffer)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, errors.New("Tailscale route response unavailable")
		}
		messages, err := route.ParseRIB(route.RIBTypeRoute, buffer[:count])
		if err != nil {
			return nil, errors.New("invalid Tailscale route response")
		}
		for _, raw := range messages {
			reply, ok := raw.(*route.RouteMessage)
			if !ok || reply.ID != request.ID || reply.Seq != request.Seq || reply.Type != unix.RTM_GET {
				continue
			}
			if reply.Err != nil || reply.Index <= 0 {
				return nil, errors.New("Tailscale route is unavailable")
			}
			iface, err := net.InterfaceByIndex(reply.Index)
			if err != nil {
				return nil, errors.New("Tailscale route interface disappeared")
			}
			return iface, nil
		}
	}
}
