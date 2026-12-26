package daemon

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// UsageSeries reports data used over time by one dimension (GET
// /v1/stats/series). Query: by (app, line or device; default app), range
// (today, 7d or 30d; default 7d), top (how many items before "Other";
// default 10, at most 50).
func (s *Service) UsageSeries(v url.Values) (api.UsageSeries, error) {
	by := v.Get("by")
	if by == "" {
		by = "app"
	}
	if by != "app" && by != "line" && by != "device" {
		return api.UsageSeries{}, errorf(api.CodeBadRequest, "by is app, line or device", "unknown dimension %q", by)
	}
	rng := v.Get("range")
	if rng == "" {
		rng = "7d"
	}
	if rng != "today" && rng != "7d" && rng != "30d" {
		return api.UsageSeries{}, errorf(api.CodeBadRequest, "range is today, 7d or 30d", "unknown range %q", rng)
	}
	top := 10
	if t := v.Get("top"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 1 || n > 50 {
			return api.UsageSeries{}, errorf(api.CodeBadRequest, "top is 1 to 50", "bad top %q", t)
		}
		top = n
	}
	now := time.Now()
	// Device names as the Devices page shows them (it also counts what
	// open connections moved so far, like the other figures here).
	labels := map[string]string{}
	if by == "device" {
		if list, err := s.Devices(); err == nil {
			for _, d := range list.Devices {
				if d.Name != "" {
					if d.MAC != "" {
						labels["mac:"+d.MAC] = d.Name
					} else {
						labels[d.IP] = d.Name
					}
				}
			}
		}
	} else {
		s.sampleUsage(now)
	}
	return s.usage.series(now, by, rng, top, labels), nil
}

func (u *usageLog) series(now time.Time, by, rng string, top int, labels map[string]string) api.UsageSeries {
	var keys []string
	var src map[string]*usageDay
	u.mu.Lock()
	defer u.mu.Unlock()
	if rng == "today" {
		y, m, d := now.Date()
		for h := 0; h < 24; h++ {
			keys = append(keys, time.Date(y, m, d, h, 0, 0, 0, now.Location()).Format(usageHourLayout))
		}
		src = u.hours
	} else {
		n := 7
		if rng == "30d" {
			n = 30
		}
		for i := n - 1; i >= 0; i-- {
			keys = append(keys, now.AddDate(0, 0, -i).Format(time.DateOnly))
		}
		src = u.days
	}
	locals := u.localAddrs()
	dim := func(d *usageDay) map[string]*[2]int64 {
		switch by {
		case "line":
			return d.Vias
		case "device":
			return d.Devices
		}
		return d.Apps
	}
	out := api.UsageSeries{By: by, Range: rng, Buckets: keys, Total: make([]api.UsagePoint, len(keys)), Items: []api.UsageSeriesItem{}}
	items := map[string]*api.UsageSeriesItem{}
	for i, k := range keys {
		d := src[k]
		if d == nil {
			continue
		}
		for name, n := range dim(d) {
			if by == "device" && name != usageOther && !strings.HasPrefix(name, "mac:") {
				// Only other devices: the Devices page leaves this
				// computer's own addresses out too.
				if ip, ok := clientIP(name); !ok || locals[ip] {
					continue
				}
			}
			it := items[name]
			if it == nil {
				it = &api.UsageSeriesItem{Name: name, Label: labels[name], Series: make([]api.UsagePoint, len(keys))}
				items[name] = it
			}
			it.Series[i].Up += n[0]
			it.Series[i].Down += n[1]
			it.Up += n[0]
			it.Down += n[1]
			out.Total[i].Up += n[0]
			out.Total[i].Down += n[1]
			out.Up += n[0]
			out.Down += n[1]
		}
	}
	list := make([]*api.UsageSeriesItem, 0, len(items))
	for name, it := range items {
		if name != usageOther {
			list = append(list, it)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].Up+list[i].Down, list[j].Up+list[j].Down
		if a != b {
			return a > b
		}
		return list[i].Name < list[j].Name
	})
	// Past top, and the names over the stored limits: one item, last.
	other := items[usageOther]
	if len(list) > top {
		if other == nil {
			other = &api.UsageSeriesItem{Name: usageOther, Series: make([]api.UsagePoint, len(keys))}
		}
		for _, it := range list[top:] {
			for i := range it.Series {
				other.Series[i].Up += it.Series[i].Up
				other.Series[i].Down += it.Series[i].Down
			}
			other.Up += it.Up
			other.Down += it.Down
		}
		list = list[:top]
	}
	for _, it := range list {
		out.Items = append(out.Items, *it)
	}
	if other != nil && other.Up+other.Down > 0 {
		other.Other = true
		out.Items = append(out.Items, *other)
	}
	return out
}
