package daemon

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// Removing a subscription saves a recovery point first; restoring it brings
// the subscription, its place in the group and its lines back. While its
// address does not answer the restore is refused, and nothing changes.
func TestRemoveSubscriptionCanBeUndone(t *testing.T) {
	var down atomic.Bool
	line := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture")) + "@127.0.0.1:9#a-1\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(line))
	}))
	defer srv.Close()
	s, _ := newHistService(t)
	var add api.SubscriptionAdd
	add.Name, add.URL, add.Group, add.Update = "a", srv.URL, "Proxy", true
	if _, err := s.AddSubscription(context.Background(), add); err != nil {
		t.Fatal(err)
	}
	// The choice of a group deleted since stays in the state; it must not
	// make the recovery point unusable.
	s.st.Selected["Deleted group"] = "a-1"
	if ch, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"a"}, DryRun: true}); err != nil || ch.BackupID != "" || len(s.prof.Subscriptions) != 1 {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	ch, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if ch.BackupID == "" || ch.BackupAt == nil || len(s.prof.Subscriptions) != 0 {
		t.Fatalf("removed: %+v", ch)
	}
	undo := api.RestorePreviewRequest{BackupID: ch.BackupID, ExpectRevision: ch.Revision}

	down.Store(true)
	if v, err := s.PreviewRestore(undo); err == nil && v.CanApply {
		t.Fatal("restorable while the address does not answer")
	}
	if len(s.prof.Subscriptions) != 0 {
		t.Fatal("a refused restore changed the profile")
	}

	down.Store(false)
	v, err := s.PreviewRestore(undo)
	if err != nil || !v.CanApply {
		t.Fatalf("preview: %+v %v", v, err)
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.st.Selected["Deleted group"]; ok {
		t.Fatal("the deleted group's choice came back")
	}
	subs := s.Subscriptions(false)
	if len(subs) != 1 || subs[0].Name != "a" || subs[0].Nodes != 1 {
		t.Fatalf("restored: %+v", subs)
	}
	for _, g := range s.prof.Groups {
		if g.Name == "Proxy" && (len(g.Use) != 1 || g.Use[0] != "a") {
			t.Fatalf("Proxy uses %v", g.Use)
		}
	}
}
