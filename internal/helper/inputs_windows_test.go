package helper

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

type fakeInputObject struct {
	info     windowsInputInfo
	children map[string]*fakeInputObject
}
type fakeWindowsInputs struct {
	root                   *fakeInputObject
	handles                map[windows.Handle]*fakeInputObject
	next                   windows.Handle
	opens, closed, queries int
	target                 string
	targets                map[string]string
	names                  []string
	failAt                 int
}

func (f *fakeWindowsInputs) volume(drive string) (string, error) {
	if target, ok := f.targets[drive]; ok {
		return target, nil
	}
	f.queries++
	if f.target != "" {
		return f.target, nil
	}
	return `\Device\HarddiskVolume1`, nil
}
func (f *fakeWindowsInputs) open(parent windows.Handle, name string, dir bool) (windows.Handle, windowsInputInfo, error) {
	f.opens++
	f.names = append(f.names, name)
	if f.failAt == f.opens {
		return 0, windowsInputInfo{}, errors.New("injected open failure")
	}
	obj := f.root
	if parent != 0 {
		obj = f.handles[parent].children[strings.ToLower(name)]
	}
	if obj == nil {
		return 0, windowsInputInfo{}, os.ErrNotExist
	}
	f.next++
	if f.handles == nil {
		f.handles = make(map[windows.Handle]*fakeInputObject)
	}
	f.handles[f.next] = obj
	return f.next, obj.info, nil
}
func (f *fakeWindowsInputs) close(h windows.Handle) {
	if _, ok := f.handles[h]; !ok {
		panic("double close")
	}
	delete(f.handles, h)
	f.closed++
}
func fakeInputTree() *fakeWindowsInputs {
	id := byte(0)
	dir := func() *fakeInputObject {
		id++
		return &fakeInputObject{info: windowsInputInfo{id: windowsInputID{volume: 1, file: [16]byte{id}}, attributes: windows.FILE_ATTRIBUTE_DIRECTORY}, children: make(map[string]*fakeInputObject)}
	}
	root, users, owner, sub := dir(), dir(), dir(), dir()
	root.children["users"] = users
	users.children["owner"] = owner
	owner.children["sub"] = sub
	leaf := &fakeInputObject{info: windowsInputInfo{id: windowsInputID{volume: 1, file: [16]byte{99}}, links: 1}}
	sub.children["input.pem"] = leaf
	owner.children["sub~1"] = sub // same object via an 8.3 spelling
	users.children["owner~1"] = owner
	return &fakeWindowsInputs{root: root}
}
func TestWindowsInputRejectsUnsafePathsBeforeAnyLookup(t *testing.T) {
	for i, path := range rejectedWindowsPaths() {
		for _, badHome := range []bool{false, true} {
			p, home := path, `C:\Users\Owner`
			if badHome {
				p, home = `C:\Users\Owner\input.pem`, path
			}
			fs := fakeInputTree()
			pin, err := pinWindowsInput(p, home, fs)
			if pin != nil || err == nil || fs.opens != 0 || fs.queries != 0 {
				t.Fatalf("case %d home=%v opened filesystem", i, badHome)
			}
		}
	}
	fs := fakeInputTree()
	if _, err := pinWindowsInput(`C:\`+strings.Repeat(`a\`, 129)+`file`, `C:\Users\Owner`, fs); err == nil || fs.queries != 0 {
		t.Fatal("deep path reached drive query")
	}
}
func TestWindowsInputRejectsMappedNetworkAndSubstBeforeOpen(t *testing.T) {
	for _, target := range []string{`\Device\Mup\server\share`, `\Device\LanmanRedirector\server\share`, `\??\C:\Users\Owner`, `\Device\HarddiskVolume1\alias`, `\Device\HarddiskVolumeShadowCopy1`, ""} {
		if target == "" {
			continue
		}
		fs := fakeInputTree()
		fs.target = target
		if _, err := pinWindowsInput(`C:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil || fs.opens != 0 {
			t.Fatal("non-local mapping reached object open")
		}
	}
}
func TestWindowsInputUsesIdentityAndReleasesPins(t *testing.T) {
	fs := fakeInputTree()
	pin, err := pinWindowsInput(`D:\users\OWNER~1\SUB~1\input.pem`, `C:\Users\Owner`, fs)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.handles) != 8 {
		t.Fatalf("expected full held ancestry, got %d", len(fs.handles))
	}
	pin.close()
	pin.close()
	if len(fs.handles) != 0 || fs.closed != fs.opens {
		t.Fatal("leaked or double-closed handles")
	}
}
func TestWindowsInputRejectsReparseWithoutFollowingTarget(t *testing.T) {
	for _, where := range []string{"root", "users", "home", "source", "leaf"} {
		fs := fakeInputTree()
		users := fs.root.children["users"]
		home := users.children["owner"]
		sub := home.children["sub"]
		obj := map[string]*fakeInputObject{"root": fs.root, "users": users, "home": home, "source": sub, "leaf": sub.children["input.pem"]}[where]
		obj.info.attributes |= windows.FILE_ATTRIBUTE_REPARSE_POINT
		// Model a UNC target: there is no child to open beyond this object. Native
		// local-link tests below verify the no-follow syscall behavior separately.
		obj.children = map[string]*fakeInputObject{"unc-target-must-never-open": {}}
		if _, err := pinWindowsInput(`C:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil {
			t.Fatal("reparse accepted")
		}
		expected := map[string]int{"root": 1, "users": 2, "home": 3, "source": 7, "leaf": 8}[where]
		if fs.opens != expected {
			t.Fatalf("%s reparse: opened %d objects, wanted stop at %d", where, fs.opens, expected)
		}
		for _, name := range fs.names {
			if name == "unc-target-must-never-open" || where == "source" && name == "input.pem" {
				t.Fatal("followed reparse target")
			}
		}
		if len(fs.handles) != 0 {
			t.Fatal("failure leaked pins")
		}
	}
}
func TestWindowsInputClosesEveryPartialWalk(t *testing.T) {
	for i := 1; i <= 8; i++ {
		fs := fakeInputTree()
		fs.failAt = i
		if _, err := pinWindowsInput(`C:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil || len(fs.handles) != 0 {
			t.Fatalf("open failure %d leaked handles", i)
		}
	}
}
func TestWindowsInputDeniesOutsideBeforeLeafAndSpecialFiles(t *testing.T) {
	fs := fakeInputTree()
	if _, err := pinWindowsInput(`C:\Users\outside.pem`, `C:\Users\Owner`, fs); err == nil {
		t.Fatal("outside input accepted")
	}
	for _, name := range fs.names {
		if name == "outside.pem" {
			t.Fatal("opened outside leaf")
		}
	}
	for _, attr := range []uint32{windows.FILE_ATTRIBUTE_OFFLINE, windows.FILE_ATTRIBUTE_DIRECTORY, 0x40000, 0x400000} {
		fs = fakeInputTree()
		fs.root.children["users"].children["owner"].children["sub"].children["input.pem"].info.attributes = attr
		if _, err := pinWindowsInput(`C:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil || len(fs.handles) != 0 {
			t.Fatal("special input accepted or leaked handles")
		}
	}
	fs = fakeInputTree()
	fs.root.children["users"].children["owner"].children["sub"].children["input.pem"].info.links = 2
	if _, err := pinWindowsInput(`C:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil {
		t.Fatal("hard-linked input accepted")
	}
}
func TestWindowsInputNativePinsAndRejectsLocalSymlinks(t *testing.T) {
	home := t.TempDir()
	sub := filepath.Join(home, "sub-$%{}~")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(sub, "input-{tag}.pem")
	if err := os.WriteFile(input, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	pin, err := pinWindowsInput(input, home, nativeWindowsInputs{})
	if err != nil {
		t.Fatal(err)
	}
	var nread uint32
	if err := windows.ReadFile(pin.handles[len(pin.handles)-1], make([]byte, 1), &nread, nil); err == nil || nread != 0 {
		pin.close()
		t.Fatal("metadata pin permitted content reads before authorization")
	}
	if err := os.Rename(sub, sub+"-moved"); err == nil {
		pin.close()
		t.Fatal("held ancestor could be renamed")
	}
	pin.close()
	if err := os.Rename(sub, sub+"-moved"); err != nil {
		t.Fatal("ancestor stayed pinned", err)
	}
	if err := os.Rename(sub+"-moved", sub); err != nil {
		t.Fatal(err)
	}
	if _, err := validateInputPath(input, strings.ToUpper(home)); err != nil {
		t.Fatal("case alias lost object identity", err)
	}
	target := t.TempDir()
	// A missed no-follow check must succeed on the outside target and fail this
	// test, rather than hiding behind a missing-file error.
	if err := os.WriteFile(filepath.Join(target, "input.pem"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink privilege/developer mode unavailable")
	}
	if _, err := pinWindowsInput(filepath.Join(link, "input.pem"), home, nativeWindowsInputs{}); err == nil {
		t.Fatal("directory symlink accepted")
	}
	fileLink := filepath.Join(home, "file-link.pem")
	if err := os.Symlink(input, fileLink); err != nil {
		t.Fatal(err)
	}
	if _, err := pinWindowsInput(fileLink, home, nativeWindowsInputs{}); err == nil {
		t.Fatal("leaf symlink accepted")
	}
	if _, err := pinWindowsHome(link, nativeWindowsInputs{}); err == nil {
		t.Fatal("home symlink accepted")
	}
}
func TestWindowsPreparationNeverReturnsSourcePaths(t *testing.T) {
	if _, err := prepareConfig([]byte(`{"certificate":{"certificate_path":"C:\\not-opened\\input.pem"}}`), `C:\not-opened`, `C:\private`, 0); err == nil || !strings.Contains(err.Error(), "client-token") {
		t.Fatal("raw Windows path returned without token/copy authorization", err)
	}
}

func TestWindowsInputRejectsDifferentNativeVolumeWithClonedIDs(t *testing.T) {
	fs := fakeInputTree()
	fs.targets = map[string]string{"D:": `\Device\HarddiskVolume2`}
	// Both fake drives return the same volume serial/file IDs. A clone cannot
	// become the authorized home merely by duplicating those values.
	if _, err := pinWindowsInput(`D:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil {
		t.Fatal("cloned-volume identity accepted")
	}
	if fs.opens != 3 || len(fs.handles) != 0 {
		t.Fatal("different native volume was opened or leaked home pins")
	}
	fs = fakeInputTree()
	fs.targets = map[string]string{"D:": `\Device\Mup\server\share`}
	if _, err := pinWindowsInput(`D:\Users\Owner\sub\input.pem`, `C:\Users\Owner`, fs); err == nil || fs.opens != 3 || len(fs.handles) != 0 {
		t.Fatal("source network mapping reached object open")
	}
}
