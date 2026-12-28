package daemon

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUsageSeriesTodayIsHourly(t *testing.T) {
	var u usageLog
	u.load(filepath.Join(t.TempDir(), "stats.json"))
	now := time.Date(2026, 12, 1, 15, 30, 0, 0, time.Local)
	at := func(h int) (string, string) {
		x := time.Date(2026, 12, 1, h, 10, 0, 0, time.Local)
		return x.Format(time.DateOnly), x.Format(usageHourLayout)
	}
	d, h := at(9)
	u.countAt(d, h, "Chrome", "jp-1", 100, 1000, "192.168.1.20")
	d, h = at(15)
	u.countAt(d, h, "Chrome", "jp-1", 1, 10)
	u.countAt(d, h, "Slack", "DIRECT", 5, 50)

	s := u.series(now, "app", "today", 10, nil)
	if len(s.Buckets) != 24 || s.Buckets[9] != "2026-12-01T09" || s.Buckets[15] != "2026-12-01T15" {
		t.Fatalf("buckets = %v", s.Buckets)
	}
	if s.Up != 106 || s.Down != 1060 || s.Total[9].Down != 1000 || s.Total[15].Down != 60 {
		t.Fatalf("totals = %d/%d %+v", s.Up, s.Down, s.Total)
	}
	if len(s.Items) != 2 || s.Items[0].Name != "Chrome" || s.Items[0].Series[9].Down != 1000 || s.Items[0].Series[15].Down != 10 {
		t.Fatalf("items = %+v", s.Items)
	}
	lines := u.series(now, "line", "today", 10, nil)
	if lines.Items[0].Name != "jp-1" || lines.Items[1].Name != "DIRECT" {
		t.Fatalf("lines = %+v", lines.Items)
	}
	// Days keep the same bytes for the 7- and 30-day ranges.
	week := u.series(now, "app", "7d", 10, nil)
	if len(week.Buckets) != 7 || week.Buckets[6] != "2026-12-01" || week.Total[6].Down != 1060 {
		t.Fatalf("week = %v %+v", week.Buckets, week.Total)
	}
	if month := u.series(now, "app", "30d", 10, nil); len(month.Buckets) != 30 {
		t.Fatalf("30d has %d buckets", len(month.Buckets))
	}
}

func TestUsageSeriesTopAndOther(t *testing.T) {
	var u usageLog
	u.load(filepath.Join(t.TempDir(), "stats.json"))
	now := time.Now()
	day, hour := now.Format(time.DateOnly), now.Format(usageHourLayout)
	for i := 1; i <= 5; i++ {
		u.countAt(day, hour, fmt.Sprintf("app%d", i), "jp", int64(i), int64(i*10))
	}
	u.countAt(day, hour, usageOther, "jp", 1, 1) // connections without a known program
	s := u.series(now, "app", "today", 3, nil)
	if len(s.Items) != 4 || s.Items[0].Name != "app5" || s.Items[2].Name != "app3" {
		t.Fatalf("items = %+v", s.Items)
	}
	other := s.Items[3]
	// app1 and app2 past the top, and the stored "Other": one item, last.
	if !other.Other || other.Name != usageOther || other.Up != 1+2+1 || other.Down != 10+20+1 {
		t.Fatalf("other = %+v", other)
	}
	var sum int64
	for _, it := range s.Items {
		sum += it.Down
	}
	if sum != s.Down {
		t.Fatalf("items add up to %d, total %d", sum, s.Down)
	}
}

func TestUsageSeriesDevicesUseNames(t *testing.T) {
	var u usageLog
	u.load(filepath.Join(t.TempDir(), "stats.json"))
	now := time.Now()
	day, hour := now.Format(time.DateOnly), now.Format(usageHourLayout)
	u.countAt(day, hour, "App", "jp", 1, 100, "192.168.1.20")
	u.countAt(day, hour, "App", "jp", 1, 50, "192.168.1.21")
	u.countAt(day, hour, "App", "jp", 1, 999) // this computer: no device
	s := u.series(now, "device", "today", 10, map[string]string{"192.168.1.20": "iPhone"})
	if len(s.Items) != 2 || s.Items[0].Label != "iPhone" || s.Items[1].Label != "" || s.Items[1].Name != "192.168.1.21" {
		t.Fatalf("devices = %+v", s.Items)
	}
	if s.Down != 150 {
		t.Fatalf("device total %d counts this computer", s.Down)
	}
}

// Names beyond the per-day and per-hour limits count under Other, and a
// day full of distinct names keeps stats.json small.
func TestUsageLimitsAndFileSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	var u usageLog
	u.noLocals = true // isolated bucket compatibility, independent of the host LAN IP
	u.load(path)
	now := time.Now()
	// The worst case: every day of the retention full of long, distinct names.
	for d := 0; d < usageDays; d++ {
		at := now.AddDate(0, 0, -d)
		day, hour := at.Format(time.DateOnly), ""
		if d < usageHourDays {
			hour = at.Format(usageHourLayout)
		}
		for i := 0; i < 400; i++ {
			name := fmt.Sprintf("%024d", i) // longer than most process, line and device names
			u.countAt(day, hour, "app-"+name, "line-"+name, 1, 1, fmt.Sprintf("10.0.%d.%d", i/250, i%250+1))
		}
	}
	today := u.days[now.Format(time.DateOnly)]
	if len(today.Apps) != usageDayNames+1 || today.Apps[usageOther][0] != 400-usageDayNames {
		t.Fatalf("day apps: %d names, Other %v", len(today.Apps), today.Apps[usageOther])
	}
	hour := u.hours[now.Format(usageHourLayout)]
	if len(hour.Devices) != usageHourNames+1 || hour.Devices[usageOther][1] != 400-usageHourNames {
		t.Fatalf("hour devices: %d names, Other %v", len(hour.Devices), hour.Devices[usageOther])
	}
	u.save()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > 1536<<10 {
		t.Fatalf("stats.json is %d bytes", st.Size())
	}
	t.Logf("worst-case stats.json: %d KB", st.Size()>>10)
}

func TestUsageHoursPruned(t *testing.T) {
	var u usageLog
	u.load(filepath.Join(t.TempDir(), "stats.json"))
	now := time.Now()
	old := now.AddDate(0, 0, -3)
	u.countAt(old.Format(time.DateOnly), old.Format(usageHourLayout), "A", "jp", 1, 1)
	u.countAt(now.Format(time.DateOnly), now.Format(usageHourLayout), "A", "jp", 1, 1)
	u.pruneLocked(now)
	if len(u.hours) != 1 || len(u.days) != 2 {
		t.Fatalf("hours %d days %d: hourly detail older than %d days kept, or days dropped", len(u.hours), len(u.days), usageHourDays)
	}
}

// stats.json from before hourly detail still loads.
func TestUsageOldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	today := time.Now().Format(time.DateOnly)
	if err := os.WriteFile(path, []byte(`{"version":1,"days":{"`+today+`":{"apps":{"Chrome":[1,2]},"vias":{"jp":[1,2]}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var u usageLog
	u.noLocals = true // isolated bucket compatibility, independent of the host LAN IP
	u.load(path)
	// This fixture tests file compatibility, not physical host addresses.
	u.noLocals = true
	if s := u.series(time.Now(), "app", "7d", 10, nil); s.Down != 2 || len(s.Items) != 1 {
		t.Fatalf("old file: %+v", s)
	}
	u.countAt(today, time.Now().Format(usageHourLayout), "Chrome", "jp", 1, 1, "192.168.1.9")
	if s := u.series(time.Now(), "device", "today", 10, nil); s.Down != 1 {
		t.Fatalf("counting after an old file: %+v", s)
	}
}

func TestUsageSeriesQuery(t *testing.T) {
	s, _ := newHistService(t)
	for _, q := range []string{"by=os", "range=1y", "top=0", "top=51", "top=x"} {
		v, _ := url.ParseQuery(q)
		if _, err := s.UsageSeries(v); err == nil {
			t.Errorf("%s accepted", q)
		}
	}
	v, _ := url.ParseQuery("")
	got, err := s.UsageSeries(v)
	if err != nil || got.By != "app" || got.Range != "7d" || len(got.Buckets) != 7 {
		t.Fatalf("defaults: %+v %v", got, err)
	}
}
