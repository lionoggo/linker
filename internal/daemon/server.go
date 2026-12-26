package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/version"
)

// Endpoint is how clients find and authenticate to a running daemon. It is
// written to <home>/daemon.json with mode 0600.
type Endpoint struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// EndpointPath is the daemon file under home.
func EndpointPath(home string) string { return filepath.Join(home, "daemon.json") }

// ReadEndpoint loads the daemon file.
func ReadEndpoint(home string) (Endpoint, error) {
	var e Endpoint
	b, err := os.ReadFile(EndpointPath(home))
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(b, &e)
	return e, err
}

// removeEndpoint deletes the daemon file when it is still this daemon's
// (its token). The API listener closes before the core has stopped, so a
// new daemon can start and write its own file while this one shuts down;
// that file must stay.
func removeEndpoint(home, token string) {
	if e, err := ReadEndpoint(home); err == nil && e.Token != token {
		return
	}
	_ = os.Remove(EndpointPath(home))
}

// Handler returns the HTTP API for s, protected by token.
func Handler(s *Service, token string) http.Handler {
	return authorize(token, routes(s))
}

// InProcessHandler serves the API without a token, for a caller in the
// same process (the desktop app's webview, which has no network origin).
func InProcessHandler(s *Service) http.Handler { return routes(s) }

func authorize(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			writeError(w, errorf(api.CodeUnauthorized, "read the token from the daemon file (linker does this for you)", "missing or wrong token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func routes(s *Service) http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, fn func(r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(r)
			if err != nil {
				writeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	assistantRoutes(s, h)
	h("GET /v1/net/audit", func(r *http.Request) (any, error) {
		v := r.URL.Query().Get("redact")
		if v != "" && v != "true" && v != "false" {
			return nil, errorf(api.CodeBadRequest, "use true or false", "redact must be boolean")
		}
		redact := v != "false"
		return s.NetworkAudit(r.Context(), r.URL.Query()["target"], redact)
	})
	h("GET /v1/status", func(r *http.Request) (any, error) {
		st := s.Status()
		if r.URL.Query().Get("brief") == "true" {
			st.Groups = briefGroups(st.Groups)
		}
		return st, nil
	})
	// The desktop app answers /v1/app itself ({"app": true}, before this
	// handler): here, a daemon outside the app says so.
	h("GET /v1/app", func(r *http.Request) (any, error) { return appInfo(s, false), nil })
	// The web address answers this path itself (refused there): only a
	// holder of the API token makes sign-in links.
	h("POST /v1/web/login-link", func(r *http.Request) (any, error) {
		var req api.WebLoginLinkRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.WebLoginLink(req), nil
	})
	h("POST /v1/core/start", func(r *http.Request) (any, error) {
		var req api.StartRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.Start(req)
	})
	h("POST /v1/core/stop", func(r *http.Request) (any, error) {
		var req api.StopRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.DryRun {
			return s.StopPreview(), nil
		}
		if req.Force {
			return s.ForceStop()
		}
		return s.Stop()
	})
	h("POST /v1/profile/backup", func(r *http.Request) (any, error) {
		var req api.BackupExportRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ExportBackup(req)
	})
	h("GET /v1/profile/backups", func(r *http.Request) (any, error) { return s.ListBackups() })
	h("POST /v1/profile/checkpoint", func(r *http.Request) (any, error) {
		var req api.Checkpoint
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.Checkpoint(req)
	})
	h("POST /v1/profile/restore/preview", func(r *http.Request) (any, error) {
		var req api.RestorePreviewRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PreviewRestoreContext(r.Context(), req)
	})
	h("POST /v1/profile/restore", func(r *http.Request) (any, error) {
		var req api.RestoreRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RestoreBackup(req)
	})
	h("GET /v1/profile", func(r *http.Request) (any, error) { return s.GetProfile(r.URL.Query().Get("secrets") == "true"), nil })
	h("GET /v1/profile/detect", func(r *http.Request) (any, error) { return s.DetectProfiles(), nil })
	h("POST /v1/profile/migrate", func(r *http.Request) (any, error) {
		var req api.ProfileMigration
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.MigrateProfile(req)
	})
	h("PUT /v1/profile", func(r *http.Request) (any, error) {
		var req api.Profile
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PutProfile(req)
	})
	h("POST /v1/profile/check", func(r *http.Request) (any, error) {
		var req api.Profile
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckProfile(req.YAML)
	})
	h("GET /v1/profile/compiled", func(r *http.Request) (any, error) { return s.Compiled() })
	h("POST /v1/profile/import-surge", func(r *http.Request) (any, error) {
		var req api.SurgeImport
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ImportSurge(req)
	})
	h("POST /v1/profile/import-clash", func(r *http.Request) (any, error) {
		var req api.ClashImport
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ImportClash(req)
	})
	h("POST /v1/mode", func(r *http.Request) (any, error) {
		var req api.ModeRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetMode(req)
	})
	h("GET /v1/nodes", func(r *http.Request) (any, error) {
		list, err := s.Nodes(r.URL.Query().Get("secrets") == "true")
		if err != nil {
			return nil, err
		}
		return s.filterNodes(list, r.URL.Query())
	})
	h("GET /v1/nodes/share", func(r *http.Request) (any, error) {
		return s.NodeShare(r.URL.Query().Get("name"), r.URL.Query().Get("secrets") == "true")
	})
	h("POST /v1/nodes/export", func(r *http.Request) (any, error) {
		var req api.NodesExport
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.NodesExport(req, r.URL.Query().Get("secrets") == "true")
	})
	h("POST /v1/nodes/import", func(r *http.Request) (any, error) {
		var req api.ImportRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ImportNodes(req)
	})
	h("GET /v1/nodes/duplicates", func(r *http.Request) (any, error) {
		return s.DuplicateLines()
	})
	h("POST /v1/nodes/duplicates/remove", func(r *http.Request) (any, error) {
		var req api.DuplicateRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveDuplicateLines(req)
	})
	h("POST /v1/nodes/remove", func(r *http.Request) (any, error) {
		var req api.NamesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveNodes(req)
	})
	h("POST /v1/check", func(r *http.Request) (any, error) {
		var req api.CheckRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckSites(r.Context(), req.Sites)
	})
	h("GET /v1/regions", func(r *http.Request) (any, error) { return s.Regions(), nil })
	h("POST /v1/regions/locate", func(r *http.Request) (any, error) {
		var req api.LocateRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.LocateNodes(r.Context(), req.Names, req.Force)
	})
	h("GET /v1/unlock", func(r *http.Request) (any, error) { return s.Unlock() })
	h("POST /v1/unlock/check", func(r *http.Request) (any, error) {
		var req api.UnlockCheckRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckUnlock(r.Context(), req)
	})
	h("POST /v1/unlock/cancel", func(r *http.Request) (any, error) { return s.CancelUnlock() })
	h("POST /v1/unlock/update", func(r *http.Request) (any, error) {
		var req api.UnlockUpdateRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UpdateUnlockList(r.Context(), req)
	})
	h("GET /v1/apps", func(r *http.Request) (any, error) { return s.Apps(), nil })
	h("GET /v1/events", func(r *http.Request) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		return s.Events(n), nil
	})
	h("GET /v1/temporary", func(r *http.Request) (any, error) { return s.TempRules(), nil })
	h("POST /v1/temporary/extend", func(r *http.Request) (any, error) {
		var req api.TempChange
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ExtendTemp(req)
	})
	h("POST /v1/temporary/remove", func(r *http.Request) (any, error) {
		var req api.TempChange
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveTemp(req)
	})
	h("GET /v1/modules", func(r *http.Request) (any, error) {
		return s.Modules(r.URL.Query().Get("secrets") == "true"), nil
	})
	h("POST /v1/modules/preview", func(r *http.Request) (any, error) {
		var req api.ModuleSource
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PreviewModule(r.Context(), req)
	})
	h("POST /v1/modules/apply", func(r *http.Request) (any, error) {
		var req api.ModuleApply
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ApplyModule(req)
	})
	h("POST /v1/modules/update", func(r *http.Request) (any, error) {
		var req api.ModuleRef
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckModule(r.Context(), req)
	})
	for _, on := range []bool{true, false} {
		path := "POST /v1/modules/disable"
		if on {
			path = "POST /v1/modules/enable"
		}
		h(path, func(r *http.Request) (any, error) {
			var req api.ModuleRef
			if err := decode(r, &req); err != nil {
				return nil, err
			}
			return s.SetModuleEnabled(req, on)
		})
	}
	h("POST /v1/modules/set", func(r *http.Request) (any, error) {
		var req api.ModuleSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetModule(req)
	})
	h("POST /v1/modules/remove", func(r *http.Request) (any, error) {
		var req api.ModuleRef
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveModule(req)
	})
	h("GET /v1/notifications", func(r *http.Request) (any, error) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		return s.Notifications(since), nil
	})
	h("GET /v1/backups/webdav", func(r *http.Request) (any, error) { return s.WebDAV(), nil })
	h("PATCH /v1/backups/webdav", func(r *http.Request) (any, error) {
		var req api.WebDAVPatch
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetWebDAV(req)
	})
	h("GET /v1/backups/webdav/files", func(r *http.Request) (any, error) { return s.WebDAVFiles(r.Context()) })
	h("POST /v1/backups/webdav/test", func(r *http.Request) (any, error) {
		var req api.WebDAVTestRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.TestWebDAV(r.Context(), req)
	})
	h("POST /v1/backups/webdav/upload", func(r *http.Request) (any, error) {
		var req api.WebDAVUploadRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UploadWebDAV(r.Context(), req)
	})
	h("GET /v1/backups/schedule", func(r *http.Request) (any, error) { return s.AutoBackup(), nil })
	h("PATCH /v1/backups/schedule", func(r *http.Request) (any, error) {
		var req api.AutoBackupPatch
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetAutoBackup(req)
	})
	h("POST /v1/backups/run", func(r *http.Request) (any, error) {
		var req api.AutoBackupRun
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RunAutoBackup(req)
	})
	h("PATCH /v1/notifications", func(r *http.Request) (any, error) {
		var req api.NotificationSettings
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetNotifications(req)
	})
	h("GET /v1/update", func(r *http.Request) (any, error) {
		return s.UpdateInfo(r.Context(), r.URL.Query().Get("force") != ""), nil
	})
	h("POST /v1/update/download", func(r *http.Request) (any, error) { return s.DownloadUpdate(r.Context()) })
	h("POST /v1/update/install", func(r *http.Request) (any, error) { return s.InstallUpdate(r.Context()) })
	h("POST /v1/lines/from", func(r *http.Request) (any, error) {
		var req api.LinesFromRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetLinesFrom(req)
	})
	h("POST /v1/update/cancel", func(r *http.Request) (any, error) { return s.CancelUpdateDownload(r.Context()), nil })
	h("POST /v1/update/dismiss", func(r *http.Request) (any, error) {
		var req api.UpdateDismiss
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.DismissUpdate(r.Context(), req)
	})
	h("POST /v1/tun", func(r *http.Request) (any, error) {
		var req api.TUNRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetTUN(req)
	})
	h("POST /v1/app/show", func(r *http.Request) (any, error) {
		var req api.AppShowRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !s.ShowApp(req.Args) {
			return nil, errorf(api.CodeUnsupported, "open the Linker app instead", "this Linker has no window (the CLI daemon)")
		}
		return map[string]bool{"shown": true}, nil
	})
	h("POST /v1/helper/install", func(r *http.Request) (any, error) {
		if err := s.InstallHelper(); err != nil {
			return nil, err
		}
		return s.Status(), nil
	})
	h("POST /v1/helper/approve", func(r *http.Request) (any, error) {
		if err := s.OpenHelperApproval(); err != nil {
			return nil, err
		}
		return s.Status(), nil
	})
	h("GET /v1/sites", func(r *http.Request) (any, error) { return s.Sites(), nil })
	h("POST /v1/sites/route", func(r *http.Request) (any, error) {
		var req api.SiteRouteRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RouteSite(req)
	})
	h("POST /v1/rulelists", func(r *http.Request) (any, error) {
		var req api.RuleListAdd
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.AddRuleList(r.Context(), req)
	})
	h("POST /v1/rulelists/remove", func(r *http.Request) (any, error) {
		var req api.NamesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveRuleLists(req)
	})
	h("POST /v1/rulelists/update", func(r *http.Request) (any, error) {
		var req api.NamesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UpdateRuleLists(r.Context(), req.Names)
	})
	h("GET /v1/rulesets", func(r *http.Request) (any, error) { return s.RuleSets(), nil })
	h("POST /v1/rulesets/update", func(r *http.Request) (any, error) {
		var req api.RuleSetUpdate
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UpdateRuleSets(r.Context(), req)
	})
	h("GET /v1/speed", func(r *http.Request) (any, error) { return s.Speeds(), nil })
	h("POST /v1/speed", func(r *http.Request) (any, error) {
		var req api.SpeedRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.DryRun {
			return s.PreviewSpeedPicks(r.Context())
		}
		return s.PickBySpeed(r.Context())
	})
	h("POST /v1/diagnose", func(r *http.Request) (any, error) { return s.Diagnose(r.Context()) })
	h("POST /v1/nodes/nickname", func(r *http.Request) (any, error) {
		var req api.Nickname
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetNickname(req)
	})
	h("POST /v1/nodes/via", func(r *http.Request) (any, error) {
		var req api.Via
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetVia(req)
	})
	h("GET /v1/appblock", func(r *http.Request) (any, error) { return s.AppBlockStatus(), nil })
	h("POST /v1/appblock", func(r *http.Request) (any, error) {
		var req api.AppBlockRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.BlockApp(req)
	})
	h("POST /v1/appblock/sync", func(r *http.Request) (any, error) {
		var req api.AppBlockSync
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SyncAppBlock(req)
	})
	h("POST /v1/appblock/clear", func(r *http.Request) (any, error) {
		var req api.AppBlockSync
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ClearAppBlock(req)
	})
	h("POST /v1/apps/route", func(r *http.Request) (any, error) {
		var req api.AppRoute
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RouteApp(req)
	})
	mux.HandleFunc("GET /v1/apps/icon", func(w http.ResponseWriter, r *http.Request) {
		b, err := s.AppIcon(r.URL.Query().Get("path"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(b)
	})
	// GET /v1/diagnostics: a report for support with no secret in it;
	// format=zip packs it as diagnostics.json and logs.txt, with a heap
	// profile (heap.pprof) for reports about memory use.
	mux.HandleFunc("GET /v1/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		d := s.Diagnostics()
		switch r.URL.Query().Get("format") {
		case "", "json":
			writeJSON(w, http.StatusOK, d)
		case "zip":
			var extra []ZipFile
			if h := heapProfile(); len(h) > 0 {
				extra = append(extra, ZipFile{Name: "heap.pprof", Body: h})
			}
			b, err := DiagnosticsZip(d, extra...)
			if err != nil {
				writeError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="`+DiagnosticsFilename(d.GeneratedAt)+`.zip"`)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
		default:
			writeError(w, errorf(api.CodeBadRequest, "format is json or zip", "unknown format %q", r.URL.Query().Get("format")))
		}
	})
	// GET /v1/diagnostics/profile?seconds=N: a CPU profile and the
	// goroutine stacks, for a report about high CPU use or a hang.
	h("GET /v1/diagnostics/profile", func(r *http.Request) (any, error) {
		n := 0
		if v := r.URL.Query().Get("seconds"); v != "" {
			var err error
			if n, err = strconv.Atoi(v); err != nil || n < 1 {
				return nil, errorf(api.CodeBadRequest, fmt.Sprintf("use 1 to %d seconds", ProfileMax), "bad seconds %q", v)
			}
		}
		return s.Profile(r.Context(), n)
	})
	// GET /v1/logs: the latest lines; with follow=true, new lines as
	// newline-delimited JSON until the client goes away.
	mux.HandleFunc("GET /v1/logs", func(w http.ResponseWriter, r *http.Request) {
		q, err := logQuery(r)
		if err != nil {
			writeError(w, err)
			return
		}
		if r.URL.Query().Get("follow") != "true" {
			writeJSON(w, http.StatusOK, s.Logs(q))
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		if fl != nil {
			fl.Flush()
		}
		enc := json.NewEncoder(w)
		_ = s.FollowLogs(r.Context(), q, func(lines []api.LogEntry) error {
			for _, l := range lines {
				if err := enc.Encode(l); err != nil {
					return err
				}
			}
			if fl != nil {
				fl.Flush()
			}
			return nil
		})
	})
	h("GET /v1/settings", func(r *http.Request) (any, error) { return s.Settings(), nil })
	h("PATCH /v1/settings", func(r *http.Request) (any, error) {
		var req api.SettingsPatch
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PatchSettings(req)
	})
	h("PUT /v1/settings", func(r *http.Request) (any, error) {
		var req api.Settings
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetSettings(req)
	})
	h("GET /v1/traffic", func(r *http.Request) (any, error) { return s.Traffic(), nil })
	h("GET /v1/performance", func(r *http.Request) (any, error) {
		return s.Performance(r.Context(), r.URL.Query().Get("history") == "true"), nil
	})
	h("GET /v1/connections", func(r *http.Request) (any, error) { return s.Connections() })
	h("GET /v1/requests", func(r *http.Request) (any, error) { return s.Requests(r.URL.Query()) })
	h("GET /v1/requests/apps", func(r *http.Request) (any, error) { return s.RequestApps(r.URL.Query()) })
	h("GET /v1/devices", func(r *http.Request) (any, error) { return s.Devices() })
	h("GET /v1/lan", func(r *http.Request) (any, error) { return s.LAN(r.URL.Query().Get("secrets") == "true") })
	h("POST /v1/lan/gateway/power", func(r *http.Request) (any, error) {
		var q api.GatewayPowerSet
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		return s.SetGatewayPower(q)
	})
	h("POST /v1/lan/gateway", func(r *http.Request) (any, error) {
		var req api.DesktopGatewaySet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetLANGateway(req)
	})
	h("POST /v1/gateway", func(r *http.Request) (any, error) {
		var req api.GatewaySet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetGateway(req)
	})
	h("POST /v1/devices/route", func(r *http.Request) (any, error) {
		var req api.DeviceRoute
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RouteDevice(req)
	})
	h("POST /v1/devices/name", func(r *http.Request) (any, error) {
		var req api.DeviceName
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.NameDevice(req)
	})
	h("GET /v1/stats", func(r *http.Request) (any, error) { return s.Usage(r.URL.Query()) })
	h("GET /v1/stats/series", func(r *http.Request) (any, error) { return s.UsageSeries(r.URL.Query()) })
	h("GET /v1/network", func(r *http.Request) (any, error) { return s.NetworkInfo(), nil })
	h("POST /v1/network/policies", func(r *http.Request) (any, error) {
		var req api.NetworkPolicyRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetNetworkPolicy(req)
	})
	h("POST /v1/connections/close", func(r *http.Request) (any, error) {
		var req api.CloseRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CloseConnections(req)
	})
	h("GET /v1/groups", func(r *http.Request) (any, error) { return s.Groups() })
	h("GET /v1/groups/config", func(r *http.Request) (any, error) { return s.GroupConfig(), nil })
	h("POST /v1/groups/set", func(r *http.Request) (any, error) {
		var req api.GroupSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetGroup(req)
	})
	h("POST /v1/groups/probe", func(r *http.Request) (any, error) {
		var req api.GroupProbeRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ProbeGroup(r.Context(), req)
	})
	h("POST /v1/groups/add-auto", func(r *http.Request) (any, error) {
		var req api.GroupAddAuto
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.AddAutoGroup(req)
	})
	h("POST /v1/groups/remove", func(r *http.Request) (any, error) {
		var req api.GroupRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveGroup(req)
	})
	h("GET /v1/listeners", func(r *http.Request) (any, error) {
		return s.Listeners(r.URL.Query().Get("secrets") == "true"), nil
	})
	h("POST /v1/listeners/set", func(r *http.Request) (any, error) {
		var req api.ListenerSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetListener(req)
	})
	h("POST /v1/listeners/remove", func(r *http.Request) (any, error) {
		var req api.ListenerRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveListener(req)
	})
	h("GET /v1/sub-rules", func(r *http.Request) (any, error) { return s.SubRuleTables(), nil })
	h("POST /v1/sub-rules/set", func(r *http.Request) (any, error) {
		var req api.SubRuleSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetSubRules(req)
	})
	h("POST /v1/sub-rules/remove", func(r *http.Request) (any, error) {
		var req api.SubRuleRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveSubRules(req)
	})
	h("GET /v1/overrides", func(r *http.Request) (any, error) {
		return s.Overrides(r.URL.Query().Get("secrets") == "true"), nil
	})
	h("POST /v1/overrides/set", func(r *http.Request) (any, error) {
		var req api.OverrideSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetOverride(req)
	})
	h("POST /v1/overrides/remove", func(r *http.Request) (any, error) {
		var req api.OverrideName
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveOverride(req)
	})
	h("POST /v1/overrides/enable", func(r *http.Request) (any, error) {
		var req api.OverrideEnable
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.EnableOverride(req)
	})
	h("POST /v1/overrides/move", func(r *http.Request) (any, error) {
		var req api.OverrideMove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.MoveOverride(req)
	})
	h("POST /v1/overrides/import-cvr", func(r *http.Request) (any, error) {
		var req api.OverrideImportCVR
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ImportCVR(req)
	})
	h("POST /v1/groups/select", func(r *http.Request) (any, error) {
		var req api.SelectRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.Select(req)
	})
	h("GET /v1/delays", func(r *http.Request) (any, error) { return s.DelaysQuery(r.URL.Query()) })
	h("POST /v1/test", func(r *http.Request) (any, error) {
		var req api.TestRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.Test(r.Context(), req)
	})
	h("GET /v1/rules", func(r *http.Request) (any, error) { return s.Rules(), nil })
	h("GET /v1/rules/types", func(r *http.Request) (any, error) { return s.RuleTypes(), nil })
	h("POST /v1/rules/check", func(r *http.Request) (any, error) {
		var req api.RuleCheck
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckRule(req), nil
	})
	h("POST /v1/rules/preview", func(r *http.Request) (any, error) {
		var req api.RuleEdit
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PreviewRuleEdit(req)
	})
	h("POST /v1/rules/apply", func(r *http.Request) (any, error) {
		var req api.RuleEditApply
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.ApplyRuleEdit(req)
	})
	h("POST /v1/rules/update", func(r *http.Request) (any, error) {
		var req api.RuleUpdate
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UpdateRule(req)
	})
	h("POST /v1/rules/add", func(r *http.Request) (any, error) {
		var req api.RuleAdd
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.AddRule(req)
	})
	h("POST /v1/rules/move", func(r *http.Request) (any, error) {
		var req api.RuleMove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.MoveRule(req)
	})
	h("POST /v1/rules/remove", func(r *http.Request) (any, error) {
		var req api.RuleRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveRule(req)
	})
	h("POST /v1/route/explain", func(r *http.Request) (any, error) {
		var req api.ExplainRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.Explain(r.Context(), req)
	})
	h("GET /v1/route/check", func(r *http.Request) (any, error) { return s.LastRouteCheck(), nil })
	h("POST /v1/route/check", func(r *http.Request) (any, error) {
		var req api.RouteCheckRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.CheckRoutes(r.Context(), req)
	})
	h("POST /v1/dns/hosts/set", func(r *http.Request) (any, error) {
		var req api.DNSHostSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetDNSHost(req)
	})
	h("POST /v1/dns/hosts/remove", func(r *http.Request) (any, error) {
		var req api.DNSHostRemove
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveDNSHost(req)
	})
	h("POST /v1/dns/query", func(r *http.Request) (any, error) {
		var req api.DNSQuery
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.DNSQuery(r.Context(), req)
	})
	h("GET /v1/subscriptions", func(r *http.Request) (any, error) {
		return s.Subscriptions(r.URL.Query().Get("secrets") == "true"), nil
	})
	h("POST /v1/subscriptions/add", func(r *http.Request) (any, error) {
		var req api.SubscriptionAdd
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.AddSubscription(r.Context(), req)
	})
	h("POST /v1/subscriptions/set", func(r *http.Request) (any, error) {
		var req api.SubscriptionSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetSubscription(req)
	})
	h("POST /v1/subscriptions/preview", func(r *http.Request) (any, error) {
		var req api.SubscriptionSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.PreviewSubscription(req)
	})
	h("POST /v1/subscriptions/update", func(r *http.Request) (any, error) {
		var req api.NamesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.UpdateSubscriptions(r.Context(), req.Names)
	})
	h("POST /v1/subscriptions/remove", func(r *http.Request) (any, error) {
		var req api.NamesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.RemoveSubscription(req)
	})
	h("POST /v1/system-proxy", func(r *http.Request) (any, error) {
		var req api.SystemProxyRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetSystemProxy(req)
	})
	// The built-in tailnet (profile tailscale) and Taildrop.
	h("GET /v1/tailscale", func(r *http.Request) (any, error) { return s.Tailscale(r.Context()), nil })
	h("PUT /v1/tailscale", func(r *http.Request) (any, error) {
		var req api.TailscaleSet
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetTailscale(req)
	})
	h("POST /v1/tailscale/login", func(r *http.Request) (any, error) {
		var req api.TailscaleLogin
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.TailscaleLogin(r.Context(), req)
	})
	h("POST /v1/tailscale/logout", func(r *http.Request) (any, error) {
		var req api.TailscaleLogout
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.TailscaleLogout(r.Context(), req)
	})
	h("PUT /v1/tailscale/exit-node", func(r *http.Request) (any, error) {
		var req api.TailscaleExitNode
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.SetTailscaleExitNode(r.Context(), req)
	})
	h("GET /v1/taildrop", func(r *http.Request) (any, error) { return s.Taildrop(r.Context()) })
	h("POST /v1/taildrop/delete", func(r *http.Request) (any, error) {
		var req api.TaildropFileRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.TaildropDelete(r.Context(), req)
	})
	h("POST /v1/taildrop/cancel", func(r *http.Request) (any, error) {
		var req api.TaildropFileRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.TaildropCancel(r.Context(), req)
	})
	// The file itself is the request body: it is streamed to the peer,
	// never buffered, so this is not a JSON endpoint.
	mux.HandleFunc("POST /v1/taildrop/send", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		peer, name := strings.TrimSpace(q.Get("peer")), strings.TrimSpace(q.Get("name"))
		dry := q.Get("dry_run") == "true"
		if peer == "" || name == "" {
			writeError(w, errorf(api.CodeBadRequest, "pass peer and name in the query string", "taildrop send needs a peer and a file name"))
			return
		}
		size := r.ContentLength
		if !dry && size < 0 {
			writeError(w, errorf(api.CodeBadRequest, "send the file with a Content-Length (a file, not a stream)", "the file's size is unknown"))
			return
		}
		var body io.Reader = r.Body
		if size >= 0 {
			body = io.LimitReader(r.Body, size)
		}
		v, err := s.TaildropSend(r.Context(), peer, name, size, body, dry)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, errorf(api.CodeNotFound, "see docs/api.md", "no endpoint %s %s", r.Method, r.URL.Path))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Which Linker answers: a client can tell it is older (the linker
		// command, installed apart from the app on Windows and Linux).
		w.Header().Set(api.VersionHeader, version.Version)
		mux.ServeHTTP(w, r)
	})
}

func decode(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		return errorf(api.CodeBadRequest, "", "read body: %v", err)
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errorf(api.CodeBadRequest, "", "bad JSON: %v", err)
	}
	return nil
}

// writeJSON answers with v; a value that cannot be encoded is an
// internal error (500), never a 200 with an empty body.
func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("linkerd: answer not encoded: %v", err)
		code = http.StatusInternalServerError
		b, _ = json.Marshal(&api.Error{Code: api.CodeInternal, Message: "the answer could not be encoded", Suggestion: "try again; report it if it repeats"})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(append(b, '\n'))
}

var statusForCode = map[string]int{
	api.CodeBadRequest:   http.StatusBadRequest,
	api.CodeNotFound:     http.StatusNotFound,
	api.CodeUnauthorized: http.StatusUnauthorized,
	api.CodeInvalid:      http.StatusUnprocessableEntity,
	api.CodeConflict:     http.StatusConflict,
	api.CodeUnavailable:  http.StatusServiceUnavailable,
	api.CodeUnsupported:  http.StatusNotImplemented,
	api.CodeInternal:     http.StatusInternalServerError,
}

func writeError(w http.ResponseWriter, err error) {
	var ae *api.Error
	if !errors.As(err, &ae) {
		ae = &api.Error{Code: api.CodeInternal, Message: err.Error()}
	}
	code, ok := statusForCode[ae.Code]
	if !ok {
		code = http.StatusInternalServerError
	}
	writeJSON(w, code, ae)
}

// RunOptions configure Run.
type RunOptions struct {
	Addr string // default 127.0.0.1:9097
	// Token, if set, is used instead of a random one (the desktop app
	// shares it with its in-process handler).
	Token string
	// Ready, if set, is closed once the API is listening.
	Ready chan<- struct{}
	// WebAddr, if set, also serves the web UI and the API there, for
	// browsers that sign in with the web password (a router's LAN).
	WebAddr string
	// FallbackPort: when Addr cannot be listened on (another program holds
	// the port, or the system reserves it), listen on a free port of the
	// same host instead. Clients find the daemon through daemon.json, which
	// records the address in use. Set it for the default address only: an
	// address someone chose should fail clearly.
	FallbackPort bool
}

// Background starts the loops a running daemon keeps going until ctx
// ends: traffic samples, the request history, the network watch, speed
// picks, subscription and rule set updates, alerts, temporary rules,
// modules, fallback groups, the update check and the memory watch. Run
// starts them; an app that serves the API in process (the phone apps)
// calls it itself.
// Shutdown stops them and waits.
func (s *Service) Background(ctx context.Context) {
	loops := []func(context.Context){s.SampleTraffic, s.TrackRequests, s.WatchNetwork,
		s.PickBySpeedLoop, s.UpdateLoop, s.WatchAlerts, s.WatchHelper, s.WatchCore, s.WatchGatewayPower, s.WatchSystemProxy, s.TempLoop, s.ModuleLoop, s.WatchFallback, s.WatchDeviceBindings, s.AutoBackupLoop, s.LoadWebDAVSecrets, s.WatchAppBlock}
	if !s.mobile() || s.platform == PlatformAndroid {
		// The iPhone's VPN learns no process for a connection; Android's
		// names the app (its package).
		loops = append(loops, s.TrackApps)
	}
	if !s.mobile() {
		// Phone memory is watched by the system, which ends apps past a limit.
		loops = append(loops, s.TailnetLoop, s.WatchPerformance)
	}
	for _, loop := range loops {
		s.goBackground(ctx, loop)
	}
	s.goBackground(ctx, func(ctx context.Context) {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.AutoUpdate(ctx)
			case <-s.ruleKick:
				s.AutoUpdate(ctx) // what is due: new subscriptions, pending rule data
			}
		}
	})
}

// NewToken returns a random API token.
func NewToken() string {
	tok := make([]byte, 24)
	_, _ = rand.Read(tok)
	return hex.EncodeToString(tok)
}

// Run serves the API until ctx is done, then stops the core and restores
// the system proxy.
func Run(ctx context.Context, s *Service, opt RunOptions) error {
	addr := opt.Addr
	if addr == "" {
		addr = "127.0.0.1:9097"
	}
	ln, err := listenAPI(addr, opt.FallbackPort)
	if err != nil {
		return err
	}
	token := opt.Token
	if token == "" {
		token = NewToken()
	}
	ep := Endpoint{Addr: ln.Addr().String(), Token: token, PID: os.Getpid()}
	b, _ := json.MarshalIndent(ep, "", "  ")
	if err := os.WriteFile(EndpointPath(s.home), b, 0o600); err != nil {
		ln.Close()
		return err
	}
	defer removeEndpoint(s.home, token)

	// SUBNET rules and network-policy overlays need a snapshot before a
	// saved running profile resumes. The watcher keeps this snapshot fresh.
	s.refreshNetwork(ctx)
	// Peers of the embedded tailnet must never reach the API.
	s.setReservedPorts(ep.Addr, opt.WebAddr)
	s.loadTailnetKey()
	if err := s.Resume(); err != nil {
		log.Printf("linkerd: resume core: %v", err)
	}
	srv := &http.Server{Handler: Handler(s, ep.Token), ReadHeaderTimeout: 10 * time.Second}
	// The loops stop when ctx ends or the service shuts down, and Shutdown
	// waits for them.
	s.Background(ctx)
	if opt.WebAddr != "" {
		go serveWeb(ctx, s, opt.WebAddr)
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Printf("linkerd: API on http://%s (token in %s)", ep.Addr, EndpointPath(s.home))
	if opt.Ready != nil {
		close(opt.Ready)
	}
	select {
	case <-ctx.Done():
	case err := <-errc:
		return errors.Join(err, s.Shutdown())
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("linkerd: API shutdown: %v", err)
	}
	return s.Shutdown()
}

// listenAPI listens on addr or, with fallback, on a free port of the same
// host when addr cannot be used. Another Linker on the same home is not
// the cause: the instance lock (internal/instance) keeps it out before
// this runs. Port 9097 is also Clash Verge's controller (#237), and on
// Windows a program in WSL listening on it is forwarded by wslrelay.
func listenAPI(addr string, fallback bool) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, nil
	}
	if fallback {
		if host, _, herr := net.SplitHostPort(addr); herr == nil {
			if ln2, err2 := net.Listen("tcp", net.JoinHostPort(host, "0")); err2 == nil {
				log.Printf("linkerd: cannot use %s (%v); using %s instead (recorded in daemon.json, where the CLI and agents find it)", addr, err, ln2.Addr())
				return ln2, nil
			}
		}
	}
	return nil, fmt.Errorf("listen %s: %w (is another linker daemon running?)", addr, err)
}

// logQuery reads GET /v1/logs's parameters.
func logQuery(r *http.Request) (api.LogQuery, error) {
	v := r.URL.Query()
	q := api.LogQuery{Level: v.Get("level"), Source: v.Get("source"), Q: v.Get("q")}
	if s := v.Get("since"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return q, errorf(api.CodeBadRequest, "since is the next value of an earlier answer", "since %q", s)
		}
		q.Since = n
	}
	if s := v.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return q, errorf(api.CodeBadRequest, "limit is a whole number", "limit %q", s)
		}
		q.Limit = n
	}
	if q.Level != "" && !slices.Contains(LogLevels, q.Level) {
		return q, errorf(api.CodeBadRequest, "level is "+strings.Join(LogLevels, ", "), "level %q", q.Level)
	}
	if q.Source != "" && q.Source != "core" && q.Source != "linker" {
		return q, errorf(api.CodeBadRequest, "source is core or linker", "source %q", q.Source)
	}
	return q, nil
}
