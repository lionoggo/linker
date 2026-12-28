//go:build windows && (amd64 || arm64)

package appblock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Supported reports whether this system can block apps.
func Supported() bool { return true }

// System is the Windows Filtering Platform firewall for this flavor.
func System(f Flavor) Firewall { return &wfp{keys: keysFor(f)} }

// The WFP objects are Linker's own: a provider and a sublayer per flavor,
// both persistent, so they and their filters stay when Linker exits and
// come back at boot before any app starts (the filter engine, BFE, loads
// them). The provider's data records the blocked executables.
type objectKeys struct {
	provider, sublayer windows.GUID
	name               string
}

func keysFor(f Flavor) objectKeys {
	switch f {
	case FlavorPreview:
		return objectKeys{mustGUID("b1fb43da-91ce-4b88-a603-fcd72f915e69"), mustGUID("4120747c-9e52-4654-a692-f64434a0a030"), "Linker Preview app block"}
	case FlavorTest:
		return objectKeys{mustGUID("9d30f5c6-8cbc-4a41-ab09-879b239d47a6"), mustGUID("04e09964-23da-4627-a4f8-0dd9be848fc3"), "Linker app block (test)"}
	}
	return objectKeys{mustGUID("cf67282a-2839-4bf0-982b-ab31e36e659c"), mustGUID("9da1df4e-a52a-4075-8768-bace29378c22"), "Linker app block"}
}

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

type wfp struct {
	keys objectKeys
	mu   sync.Mutex // one transaction at a time in this process
}

// --- fwpuclnt.dll ---

var (
	fwpuclnt                   = windows.NewLazySystemDLL("fwpuclnt.dll")
	procEngineOpen             = fwpuclnt.NewProc("FwpmEngineOpen0")
	procEngineClose            = fwpuclnt.NewProc("FwpmEngineClose0")
	procTransactionBegin       = fwpuclnt.NewProc("FwpmTransactionBegin0")
	procTransactionCommit      = fwpuclnt.NewProc("FwpmTransactionCommit0")
	procTransactionAbort       = fwpuclnt.NewProc("FwpmTransactionAbort0")
	procProviderAdd            = fwpuclnt.NewProc("FwpmProviderAdd0")
	procProviderDeleteByKey    = fwpuclnt.NewProc("FwpmProviderDeleteByKey0")
	procProviderGetByKey       = fwpuclnt.NewProc("FwpmProviderGetByKey0")
	procSubLayerAdd            = fwpuclnt.NewProc("FwpmSubLayerAdd0")
	procSubLayerDeleteByKey    = fwpuclnt.NewProc("FwpmSubLayerDeleteByKey0")
	procSubLayerGetByKey       = fwpuclnt.NewProc("FwpmSubLayerGetByKey0")
	procFilterAdd              = fwpuclnt.NewProc("FwpmFilterAdd0")
	procFilterDeleteByID       = fwpuclnt.NewProc("FwpmFilterDeleteById0")
	procFilterCreateEnumHandle = fwpuclnt.NewProc("FwpmFilterCreateEnumHandle0")
	procFilterEnum             = fwpuclnt.NewProc("FwpmFilterEnum0")
	procFilterDestroyEnum      = fwpuclnt.NewProc("FwpmFilterDestroyEnumHandle0")
	procFreeMemory             = fwpuclnt.NewProc("FwpmFreeMemory0")
	procAppIDFromFileName      = fwpuclnt.NewProc("FwpmGetAppIdFromFileName0")

	procConvertInterfaceIndexToLuid = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("ConvertInterfaceIndexToLuid")
)

// Layouts as in fwptypes.h / fwpmtypes.h on 64-bit Windows; checked by
// TestLayouts.

type displayData struct{ name, description *uint16 }

type byteBlob struct {
	size uint32
	data *byte
}

type session struct {
	key        windows.GUID
	display    displayData
	flags      uint32
	txnWaitMS  uint32
	processID  uint32
	sid        *windows.SID
	username   *uint16
	kernelMode int32
	_          [4]byte
}

type provider struct {
	key         windows.GUID
	display     displayData
	flags       uint32
	data        byteBlob
	serviceName *uint16
}

type subLayer struct {
	key          windows.GUID
	display      displayData
	flags        uint32
	providerKey  *windows.GUID
	providerData byteBlob
	weight       uint16
}

type value0 struct {
	typ uint32
	val uintptr // union: a small integer, or a pointer
}

type condition struct {
	field     windows.GUID
	matchType uint32
	value     value0
}

type action struct {
	typ        uint32
	filterType windows.GUID
}

type filter struct {
	key                windows.GUID
	display            displayData
	flags              uint32
	providerKey        *windows.GUID
	providerData       byteBlob
	layerKey           windows.GUID
	subLayerKey        windows.GUID
	weight             value0
	numConditions      uint32
	conditions         *condition
	action             action
	_                  [4]byte // C aligns the next union to 8
	providerContextKey windows.GUID
	reserved           *windows.GUID
	filterID           uint64
	effectiveWeight    value0
}

type v4AddrMask struct{ addr, mask uint32 }

type v6AddrMask struct {
	addr   [16]byte
	prefix uint8
}

const (
	rpcAuthnWinNT      = 10
	sessionFlagDynamic = 1
	providerPersistent = 1
	sublayerPersistent = 1
	filterPersistent   = 1

	fwpUint8      = 1
	fwpUint32     = 3
	fwpUint64     = 4
	fwpByteBlob   = 12
	fwpV4AddrMask = 0x100
	fwpV6AddrMask = 0x101

	matchEqual       = 0
	matchFlagsAllSet = 6

	actionBlock  = 0x1001
	actionPermit = 0x1002

	conditionFlagLoopback = 0x1

	errFilterNotFound   = 0x80320003
	errProviderNotFound = 0x80320005
	errSublayerNotFound = 0x80320007

	weightBlock  = 1
	weightPermit = 10
	weightTUN    = 12
)

var (
	layerConnectV4 = mustGUID("c38d57d1-05a7-4c33-904f-7fbceee60e82")
	layerConnectV6 = mustGUID("4a72393b-319f-44bc-84c3-ba54dcb3b6b4")
	layerAcceptV4  = mustGUID("e1cd9fe7-f4b5-4273-96c0-592e487b8650")
	layerAcceptV6  = mustGUID("a3b42c97-9f04-4672-b87e-cee9c483257f")

	condAppID          = mustGUID("d78e1e87-8644-4ea5-9437-d809ecefc971")
	condFlags          = mustGUID("632ce23b-5167-435c-86d7-e903684aa80c")
	condRemoteAddress  = mustGUID("b235ae9a-1d64-49b8-a44c-5ff3d9095045")
	condLocalInterface = mustGUID("4cd62a49-59c3-4969-b7f3-bda5d32890a4")
)

type layer struct {
	key  windows.GUID
	ipv6 bool
}

var layers = []layer{{layerConnectV4, false}, {layerConnectV6, true}, {layerAcceptV4, false}, {layerAcceptV6, true}}

// lanV4 and lanV6 are what a marked app may still reach: the local
// network (private, link-local, multicast and broadcast addresses).
var (
	lanV4 = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	lanV6 = []string{"fc00::/7", "fe80::/10", "ff00::/8"}
)

func call(name string, p *windows.LazyProc, args ...uintptr) error {
	r, _, _ := p.Call(args...)
	if r != 0 {
		return &callError{name: name, code: uint32(r)}
	}
	return nil
}

type callError struct {
	name string
	code uint32
}

func (e *callError) Error() string { return fmt.Sprintf("%s: 0x%08x", e.name, e.code) }

func (e *callError) Is(target error) bool {
	return target == ErrAccess && (e.code == 5 || e.code == 0x80070005)
}

func code(err error) uint32 {
	var ce *callError
	if errors.As(err, &ce) {
		return ce.code
	}
	return 0
}

// engine is an open WFP session.
type engine uintptr

func openEngine(dynamic bool) (engine, error) {
	var s session
	if dynamic {
		s.flags = sessionFlagDynamic
	}
	var h uintptr
	if err := call("FwpmEngineOpen0", procEngineOpen, 0, rpcAuthnWinNT, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&h))); err != nil {
		return 0, err
	}
	return engine(h), nil
}

func (e engine) close() { procEngineClose.Call(uintptr(e)) }

// transact runs fn in one WFP transaction: all of it applies, or nothing.
func (e engine) transact(fn func() error) error {
	if err := call("FwpmTransactionBegin0", procTransactionBegin, uintptr(e), 0); err != nil {
		return err
	}
	if err := fn(); err != nil {
		procTransactionAbort.Call(uintptr(e))
		return err
	}
	return call("FwpmTransactionCommit0", procTransactionCommit, uintptr(e))
}

func free(p unsafe.Pointer) {
	procFreeMemory.Call(uintptr(unsafe.Pointer(&p)))
}

// appID is WFP's identity for an executable: its NT device path, from
// its long path (an 8.3 short name does not match the running program).
func appID(exe string) ([]byte, error) {
	long := exe
	if p, err := windows.UTF16PtrFromString(exe); err == nil {
		buf := make([]uint16, windows.MAX_LONG_PATH)
		if n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf))); err == nil && n > 0 && int(n) < len(buf) {
			long = windows.UTF16ToString(buf[:n])
		}
	}
	p, err := windows.UTF16PtrFromString(long)
	if err != nil {
		return nil, err
	}
	var blob *byteBlob
	if err := call("FwpmGetAppIdFromFileName0", procAppIDFromFileName, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&blob))); err != nil {
		return nil, err
	}
	defer free(unsafe.Pointer(blob))
	return append([]byte(nil), unsafe.Slice(blob.data, blob.size)...), nil
}

// record is the provider's data: what Apply was given.
type record struct {
	Exes []string `json:"exes"`
}

func (w *wfp) Apply(exes []string) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var ids [][]byte
	var kept, missing []string
	for _, x := range exes {
		if _, err := os.Stat(x); err != nil {
			missing = append(missing, x)
			continue
		}
		id, err := appID(x)
		if err != nil {
			missing = append(missing, x)
			continue
		}
		ids = append(ids, id)
		kept = append(kept, x)
	}
	if len(kept) == 0 {
		return missing, w.clear()
	}
	e, err := openEngine(false)
	if err != nil {
		return nil, err
	}
	defer e.close()
	data, _ := json.Marshal(record{Exes: kept})
	err = e.transact(func() error {
		if err := w.deleteOurs(e); err != nil {
			return err
		}
		if err := w.ensureObjects(e, data); err != nil {
			return err
		}
		for _, id := range ids {
			if err := w.addPersistent(e, id); err != nil {
				return err
			}
		}
		return nil
	})
	return missing, err
}

func (w *wfp) Clear() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clear()
}

func (w *wfp) clear() error {
	e, err := openEngine(false)
	if err != nil {
		return err
	}
	defer e.close()
	return e.transact(func() error { return w.deleteOurs(e) })
}

func (w *wfp) Applied() ([]string, error) {
	e, err := openEngine(false)
	if err != nil {
		return nil, err
	}
	defer e.close()
	var p *provider
	if err := call("FwpmProviderGetByKey0", procProviderGetByKey, uintptr(e), uintptr(unsafe.Pointer(&w.keys.provider)), uintptr(unsafe.Pointer(&p))); err != nil {
		if code(err) == errProviderNotFound {
			return nil, nil
		}
		return nil, err
	}
	defer free(unsafe.Pointer(p))
	var r record
	if p.data.size > 0 {
		if err := json.Unmarshal(unsafe.Slice(p.data.data, p.data.size), &r); err != nil {
			return nil, fmt.Errorf("app block record: %w", err)
		}
	}
	return r.Exes, nil
}

// ensureObjects adds (or, for its data, replaces) the provider and adds
// the sublayer. Inside a transaction, after deleteOurs.
func (w *wfp) ensureObjects(e engine, data []byte) error {
	name, _ := windows.UTF16PtrFromString(w.keys.name)
	p := provider{key: w.keys.provider, display: displayData{name: name}, flags: providerPersistent,
		data: byteBlob{size: uint32(len(data)), data: &data[0]}}
	if err := call("FwpmProviderAdd0", procProviderAdd, uintptr(e), uintptr(unsafe.Pointer(&p)), 0); err != nil {
		return err
	}
	runtime.KeepAlive(data)
	sl := subLayer{key: w.keys.sublayer, display: displayData{name: name}, flags: sublayerPersistent,
		providerKey: &w.keys.provider, weight: 0xffff}
	return call("FwpmSubLayerAdd0", procSubLayerAdd, uintptr(e), uintptr(unsafe.Pointer(&sl)), 0)
}

// deleteOurs deletes every filter in this flavor's sublayer (dynamic TUN
// permits included: the caller adds them again), then the sublayer and the
// provider, so that ensureObjects can add them with new data.
func (w *wfp) deleteOurs(e engine) error {
	ids, err := w.ourFilters(e)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := call("FwpmFilterDeleteById0", procFilterDeleteByID, uintptr(e), uintptr(id)); err != nil && code(err) != errFilterNotFound {
			return err
		}
	}
	if err := call("FwpmSubLayerDeleteByKey0", procSubLayerDeleteByKey, uintptr(e), uintptr(unsafe.Pointer(&w.keys.sublayer))); err != nil && code(err) != errSublayerNotFound {
		return err
	}
	if err := call("FwpmProviderDeleteByKey0", procProviderDeleteByKey, uintptr(e), uintptr(unsafe.Pointer(&w.keys.provider))); err != nil && code(err) != errProviderNotFound {
		return err
	}
	return nil
}

// ourFilters lists the IDs of the filters in this flavor's sublayer, the
// persistent ones and any dynamic ones another session added.
func (w *wfp) ourFilters(e engine) ([]uint64, error) {
	var h uintptr
	if err := call("FwpmFilterCreateEnumHandle0", procFilterCreateEnumHandle, uintptr(e), 0, uintptr(unsafe.Pointer(&h))); err != nil {
		return nil, err
	}
	defer procFilterDestroyEnum.Call(uintptr(e), h)
	var ids []uint64
	for {
		var entries unsafe.Pointer
		var n uint32
		if err := call("FwpmFilterEnum0", procFilterEnum, uintptr(e), h, 1000, uintptr(unsafe.Pointer(&entries)), uintptr(unsafe.Pointer(&n))); err != nil {
			return nil, err
		}
		if n > 0 {
			for _, f := range unsafe.Slice((**filter)(entries), n) {
				if f.subLayerKey == w.keys.sublayer {
					ids = append(ids, f.filterID)
				}
			}
		}
		if entries != nil {
			free(entries)
		}
		if n < 1000 {
			return ids, nil
		}
	}
}

// addFilter adds one filter in this flavor's sublayer.
func (w *wfp) addFilter(e engine, l layer, persistent bool, weight uint8, act uint32, conds []condition) error {
	name, _ := windows.UTF16PtrFromString(w.keys.name)
	f := filter{
		display:       displayData{name: name},
		layerKey:      l.key,
		subLayerKey:   w.keys.sublayer,
		weight:        value0{typ: fwpUint8, val: uintptr(weight)},
		numConditions: uint32(len(conds)),
		conditions:    &conds[0],
		action:        action{typ: act},
	}
	if persistent {
		f.flags = filterPersistent
		f.providerKey = &w.keys.provider
	}
	var id uint64
	err := call("FwpmFilterAdd0", procFilterAdd, uintptr(e), uintptr(unsafe.Pointer(&f)), 0, uintptr(unsafe.Pointer(&id)))
	runtime.KeepAlive(conds)
	return err
}

func appCondition(id []byte, blob *byteBlob) condition {
	*blob = byteBlob{size: uint32(len(id)), data: &id[0]}
	return condition{field: condAppID, matchType: matchEqual, value: value0{typ: fwpByteBlob, val: uintptr(unsafe.Pointer(blob))}}
}

// addPersistent blocks one executable everywhere but loopback and the
// local network, on the connect and accept layers, IPv4 and IPv6.
func (w *wfp) addPersistent(e engine, id []byte) error {
	var blob byteBlob
	app := appCondition(id, &blob)
	v4 := make([]v4AddrMask, len(lanV4))
	for i, s := range lanV4 {
		p := netip.MustParsePrefix(s)
		a := p.Addr().As4()
		v4[i] = v4AddrMask{addr: uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3]), mask: ^uint32(0) << (32 - p.Bits())}
		if p.Bits() == 0 {
			v4[i].mask = 0
		}
	}
	v6 := make([]v6AddrMask, len(lanV6))
	for i, s := range lanV6 {
		p := netip.MustParsePrefix(s)
		v6[i] = v6AddrMask{addr: p.Addr().As16(), prefix: uint8(p.Bits())}
	}
	for _, l := range layers {
		if err := w.addFilter(e, l, true, weightBlock, actionBlock, []condition{app}); err != nil {
			return err
		}
		loop := condition{field: condFlags, matchType: matchFlagsAllSet, value: value0{typ: fwpUint32, val: conditionFlagLoopback}}
		if err := w.addFilter(e, l, true, weightPermit, actionPermit, []condition{app, loop}); err != nil {
			return err
		}
		// Conditions on the same field are OR'ed, different fields AND'ed.
		lan := []condition{app}
		if l.ipv6 {
			for i := range v6 {
				lan = append(lan, condition{field: condRemoteAddress, matchType: matchEqual, value: value0{typ: fwpV6AddrMask, val: uintptr(unsafe.Pointer(&v6[i]))}})
			}
		} else {
			for i := range v4 {
				lan = append(lan, condition{field: condRemoteAddress, matchType: matchEqual, value: value0{typ: fwpV4AddrMask, val: uintptr(unsafe.Pointer(&v4[i]))}})
			}
		}
		if err := w.addFilter(e, l, true, weightPermit, actionPermit, lan); err != nil {
			return err
		}
	}
	runtime.KeepAlive(id)
	runtime.KeepAlive(&blob)
	runtime.KeepAlive(v4)
	runtime.KeepAlive(v6)
	return nil
}

// tunPermit is a dynamic WFP session: closing it, or the process ending,
// removes its filters.
type tunPermit struct{ e engine }

func (t *tunPermit) Close() error {
	if t.e != 0 {
		t.e.close()
		t.e = 0
	}
	return nil
}

// InterfaceLUID is the LUID of the named network interface.
func InterfaceLUID(name string) (uint64, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return 0, fmt.Errorf("interface %q: %w", name, err)
	}
	var luid uint64
	if rc, _, _ := procConvertInterfaceIndexToLuid.Call(uintptr(ifi.Index), uintptr(unsafe.Pointer(&luid))); rc != 0 {
		return 0, fmt.Errorf("interface %q: %w", name, windows.Errno(rc))
	}
	return luid, nil
}

func (w *wfp) PermitTUN(exes []string, iface string) (io.Closer, error) {
	luid, err := InterfaceLUID(iface)
	if err != nil {
		return nil, err
	}
	e, err := openEngine(true)
	if err != nil {
		return nil, err
	}
	err = e.transact(func() error {
		for _, x := range exes {
			id, err := appID(x)
			if err != nil {
				continue // gone since it was blocked: nothing to let through
			}
			var blob byteBlob
			app := appCondition(id, &blob)
			on := condition{field: condLocalInterface, matchType: matchEqual, value: value0{typ: fwpUint64, val: uintptr(unsafe.Pointer(&luid))}}
			for _, l := range layers {
				if err := w.addFilter(e, l, false, weightTUN, actionPermit, []condition{app, on}); err != nil {
					return err
				}
			}
			runtime.KeepAlive(id)
			runtime.KeepAlive(&blob)
		}
		return nil
	})
	runtime.KeepAlive(&luid)
	if err != nil {
		e.close()
		if code(err) == errSublayerNotFound {
			return nil, errors.New("no app is blocked")
		}
		return nil, err
	}
	return &tunPermit{e: e}, nil
}
