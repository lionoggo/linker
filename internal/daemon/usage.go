package daemon

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/neighbor"
)

// usageDays is how many days of usage stats.json keeps.
const usageDays = 90

// usageHourLayout keys hourly buckets (local time).
const usageHourLayout = "2006-01-02T15"

// usageOther is the app name of connections whose program is unknown, and
// the name bytes go under once a day or hour holds as many names as it may.
const usageOther = "Other"

// Limits on names kept per dimension (apps, lines, devices): per day and
// per hour. Beyond them bytes count under usageOther, so stats.json stays
// small (under 1 MB with 24-character names) whatever the traffic.
const (
	usageDayNames  = 100
	usageHourNames = 50
	// usageHourDays is how many days keep hourly detail (today and
	// yesterday, so "today" is whole just after midnight).
	usageHourDays = 2
)

// usageLog counts bytes per day, by app and by line (the last hop of a
// connection's route: a node, DIRECT or REJECT), and keeps them in
// stats.json under the home directory.
type usageLog struct {
	sample sync.Mutex // one sampleUsage at a time
	// last is the byte count already counted for each open connection.
	last           map[string][2]int64
	deviceIdentity map[string]string

	mu    sync.Mutex
	path  string
	days  map[string]*usageDay // by local date, 2006-01-02
	hours map[string]*usageDay // by local hour, 2006-01-02T15 (last usageHourDays days)
	dirty bool
	// noLocals: this device is never anyone's proxy (a phone), so its own
	// addresses need not be read to tell LAN devices apart. Reading them
	// takes a netlink socket, which Android refuses apps.
	noLocals bool
}

// localAddrs is localAddresses, or none when noLocals.
func (u *usageLog) localAddrs() map[netip.Addr]bool {
	if u.noLocals {
		return nil
	}
	return localAddresses()
}

// usageDay is one day in stats.json.
type usageDay struct {
	Apps    map[string]*[2]int64 `json:"apps"` // name -> [up, down]
	Vias    map[string]*[2]int64 `json:"vias"`
	Devices map[string]*[2]int64 `json:"devices,omitempty"`
}

type usageFile struct {
	Version int                  `json:"version"`
	Days    map[string]*usageDay `json:"days"`
	Hours   map[string]*usageDay `json:"hours,omitempty"`
}

func (u *usageLog) load(path string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.path, u.days, u.hours = path, map[string]*usageDay{}, map[string]*usageDay{}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var f usageFile
	if json.Unmarshal(b, &f) == nil && f.Days != nil {
		u.days = f.Days
		if f.Hours != nil { // files from before hourly detail have none
			u.hours = f.Hours
		}
	}
}

func (u *usageLog) save() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.dirty || u.path == "" {
		return
	}
	u.pruneLocked(time.Now())
	b, err := json.Marshal(usageFile{Version: 2, Days: u.days, Hours: u.hours})
	if err != nil {
		return
	}
	tmp := u.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, u.path) == nil {
		u.dirty = false
	}
}

// pruneLocked drops days older than usageDays and hours older than
// usageHourDays.
func (u *usageLog) pruneLocked(now time.Time) {
	cut := now.AddDate(0, 0, -usageDays+1).Format(time.DateOnly)
	for d := range u.days {
		if d < cut {
			delete(u.days, d)
		}
	}
	hcut := now.AddDate(0, 0, -usageHourDays+1).Format(time.DateOnly)
	for h := range u.hours {
		if h < hcut {
			delete(u.hours, h)
		}
	}
}

// count adds bytes to day (2006-01-02) and, when hour is set
// (2006-01-02T15), to that hour, under app, via and the source device.
func (u *usageLog) count(day, app, via string, up, down int64, source ...string) {
	u.countAt(day, "", app, via, up, down, source...)
}

func (u *usageLog) countAt(day, hour, app, via string, up, down int64, source ...string) {
	if up <= 0 && down <= 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	dev := ""
	if len(source) > 0 {
		dev = source[0]
	}
	if u.days == nil {
		u.days = map[string]*usageDay{}
	}
	addUsage(u.days, day, usageDayNames, app, via, dev, up, down)
	if hour != "" {
		if u.hours == nil {
			u.hours = map[string]*usageDay{}
		}
		addUsage(u.hours, hour, usageHourNames, app, via, dev, up, down)
	}
	u.dirty = true
}

// addUsage counts bytes in the bucket at key, each dimension holding at
// most limit names (more go under usageOther).
func addUsage(buckets map[string]*usageDay, key string, limit int, app, via, dev string, up, down int64) {
	d := buckets[key]
	if d == nil {
		d = &usageDay{Apps: map[string]*[2]int64{}, Vias: map[string]*[2]int64{}, Devices: map[string]*[2]int64{}}
		buckets[key] = d
	}
	if d.Devices == nil {
		d.Devices = map[string]*[2]int64{}
	}
	add := func(m map[string]*[2]int64, k string) {
		v := m[k]
		if v == nil {
			if len(m) >= limit && k != usageOther {
				other := m[usageOther]
				if other == nil {
					other = new([2]int64)
					m[usageOther] = other
				}
				v = other
			} else {
				v = new([2]int64)
				m[k] = v
			}
		}
		v[0] += max(up, 0)
		v[1] += max(down, 0)
	}
	if dev != "" {
		add(d.Devices, dev)
	}
	add(d.Apps, app)
	add(d.Vias, via)
}

func usageApp(c core.Connection) string {
	if c.Process == "" {
		return usageOther
	}
	return displayName(c.Process)
}

func usageVia(c core.Connection) string {
	if len(c.Chain) == 0 {
		return usageOther
	}
	return c.Chain[len(c.Chain)-1]
}

// sampleUsage counts what open connections moved since the last sample
// and what newly closed ones moved before they closed. It also feeds the
// request history (pollClosed).
func (s *Service) sampleUsage(now time.Time) {
	u := &s.usage
	u.sample.Lock()
	defer u.sample.Unlock()
	if u.last == nil {
		u.last = map[string][2]int64{}
	}
	if u.deviceIdentity == nil {
		u.deviceIdentity = map[string]string{}
	}
	day, hour := now.Format(time.DateOnly), now.Format(usageHourLayout)
	locals := u.localAddrs()
	gateway := s.gatewayOn.Load() || s.lanGatewayOn.Load()
	step := func(c core.Connection) {
		prev := u.last[c.ID]
		dev, known := u.deviceIdentity[c.ID]
		if !known {
			dev = sourceDeviceIP(c, locals, gateway)
			if mac, ok := neighbor.MAC(c.SourceMAC); ok && dev != "" {
				dev = "mac:" + mac
			}
			u.deviceIdentity[c.ID] = dev
		}
		u.countAt(day, hour, usageApp(c), usageVia(c), c.Upload-prev[0], c.Download-prev[1], dev)
	}
	open := map[string]bool{}
	sampled := false
	if st, ok := s.core.(core.Stats); ok && s.core.Running() {
		if conns, err := st.Connections(); err == nil {
			sampled = true
			s.connSpeed.observe(conns, now)
			for _, c := range conns {
				step(c)
				u.last[c.ID] = [2]int64{max(c.Upload, u.last[c.ID][0]), max(c.Download, u.last[c.ID][1])}
				open[c.ID] = true
			}
		}
	}
	closed := s.pollClosed()
	for _, c := range closed {
		step(c)
		delete(u.last, c.ID)
		delete(u.deviceIdentity, c.ID)
	}
	if s.platform == PlatformAndroid {
		// A phone's apps make many short connections the Apps page's own
		// samples miss: closed ones count as seen too.
		s.apps.observe(closed, now)
	}
	// A failed snapshot must not discard counters: the next successful
	// sample would count all of an open connection again.
	if !sampled && s.core.Running() {
		return
	}
	if !sampled {
		s.connSpeed.forgetAll() // the core is off: nothing is open
	}
	// Connections gone without a close report (the core stopped) are
	// counted up to their last sample.
	for id := range u.last {
		if !open[id] {
			delete(u.last, id)
			delete(u.deviceIdentity, id)
		}
	}
}

// Usage reports bytes per day and month, by app and by line. Query:
// days (default 30, at most 90).
func (s *Service) Usage(v url.Values) (api.Usage, error) {
	days := 30
	if d := v.Get("days"); d != "" {
		n, err := strconv.Atoi(d)
		if err != nil || n < 1 {
			return api.Usage{}, errorf(api.CodeBadRequest, "pass a number of days, 1 to 90", "bad days %q", d)
		}
		days = min(n, usageDays)
	}
	now := time.Now()
	from := now.AddDate(0, 0, -days+1).Format(time.DateOnly)
	u := &s.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	out := api.Usage{Days: []api.UsageDay{}, Months: []api.UsageDay{}}
	months := map[string]*usageDay{}
	var dates []string
	for d := range u.days {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for _, d := range dates {
		day := u.days[d]
		if d >= from {
			out.Days = append(out.Days, usageEntry(d, day))
		}
		m := d[:7]
		if months[m] == nil {
			months[m] = &usageDay{Apps: map[string]*[2]int64{}, Vias: map[string]*[2]int64{}, Devices: map[string]*[2]int64{}}
		}
		merge(months[m].Apps, day.Apps)
		merge(months[m].Vias, day.Vias)
		merge(months[m].Devices, day.Devices)
	}
	var ms []string
	for m := range months {
		ms = append(ms, m)
	}
	sort.Strings(ms)
	for _, m := range ms {
		out.Months = append(out.Months, usageEntry(m, months[m]))
	}
	return out, nil
}

func merge(dst, src map[string]*[2]int64) {
	for k, v := range src {
		if dst[k] == nil {
			dst[k] = new([2]int64)
		}
		dst[k][0] += v[0]
		dst[k][1] += v[1]
	}
}

func usageEntry(date string, d *usageDay) api.UsageDay {
	list := func(m map[string]*[2]int64) []api.UsageItem {
		out := make([]api.UsageItem, 0, len(m))
		for k, v := range m {
			out = append(out, api.UsageItem{Name: k, Up: v[0], Down: v[1]})
		}
		sort.Slice(out, func(i, j int) bool {
			a, b := out[i].Up+out[i].Down, out[j].Up+out[j].Down
			if a != b {
				return a > b
			}
			return out[i].Name < out[j].Name
		})
		return out
	}
	e := api.UsageDay{Date: date, Apps: list(d.Apps), Vias: list(d.Vias), Devices: list(d.Devices)}
	for _, a := range e.Apps {
		e.Up += a.Up
		e.Down += a.Down
	}
	return e
}
