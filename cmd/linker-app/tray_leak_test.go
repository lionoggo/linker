package main

import (
	"runtime"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/chenhg5/linker/internal/traymenu"
)

// TestReleaseSubmenusFreesItems rebuilds a menu of submenus the way the
// tray does and checks the old items are freed (#239). Without
// releaseSubmenus this grows by tens of MB.
func TestReleaseSubmenusFreesItems(t *testing.T) {
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapInuse
	}
	menu := application.NewMenu()
	var subs, old []*application.Menu
	before := heap()
	for range 300 {
		releaseSubmenus(old)
		old, subs = subs, nil
		menu.Clear()
		for range 10 {
			sub := menu.AddSubmenu("group")
			subs = append(subs, sub)
			for i := range 80 {
				sub.AddRadio("line", i == 0).OnClick(func(*application.Context) {})
			}
		}
	}
	if grew := int64(heap()) - int64(before); grew > 8<<20 {
		t.Fatalf("heap grew %d KB over 300 rebuilds", grew/1024)
	}
}

// TestRetiredItemsAreFreed does the same the way macOS frees them
// (tray.retire): the replaced items, submenus included, are destroyed one
// rebuild later, and those piled up while a menu was open once it closed.
func TestRetiredItemsAreFreed(t *testing.T) {
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapInuse
	}
	menu := application.NewMenu()
	var retired traymenu.Retired[*application.MenuItem]
	before := heap()
	for n := range 300 {
		for _, it := range retired.Add(menuItems(menu), n%10 < 5) {
			it.Destroy()
		}
		menu.Clear()
		for range 10 {
			sub := menu.AddSubmenu("group")
			for i := range 80 {
				sub.AddRadio("line", i == 0).OnClick(func(*application.Context) {})
			}
			menu.AddSeparator()
		}
	}
	if n := len(menuItems(menu)); n != 20 {
		t.Fatalf("%d items in the menu, want 20", n)
	}
	if grew := int64(heap()) - int64(before); grew > 8<<20 {
		t.Fatalf("heap grew %d KB over 300 rebuilds", grew/1024)
	}
}
