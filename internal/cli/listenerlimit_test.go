package cli

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

func TestHumanListenersShowsCap(t *testing.T) {
	var b strings.Builder
	humanListeners(&b, api.ListenerList{Listeners: []profile.Listener{
		{Name: "dl", Type: "mixed", Listen: "127.0.0.1:7923", Limit: &profile.ListenerLimit{Down: 20, Up: 0.5}},
		{Name: "up", Type: "socks", Listen: "127.0.0.1:7924", Limit: &profile.ListenerLimit{Up: 5}},
		{Name: "free", Type: "http", Listen: "127.0.0.1:7925"},
	}})
	out := b.String()
	for _, want := range []string{"cap down 20 / up 0.5 Mbit/s", "cap up 5 Mbit/s"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "cap ") != 2 {
		t.Errorf("a listener without a cap shows one:\n%s", out)
	}
}
