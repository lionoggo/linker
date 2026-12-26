import Charts
import SwiftUI

/// Data usage, after the desktop's page (web/src/pages/Stats.tsx) with the
/// same API (GET /v1/stats, GET /v1/stats/series): the totals for the range,
/// today (or yesterday) and this month; a chart per hour or day; the lines
/// that used the most; and per month. A Packet Tunnel is not told which app
/// made a connection, so a phone breaks usage down by line only.
struct DataUsageView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    @State private var range = "7d"

    var body: some View {
        List {
            Section {
                LinkerSegmented(options: [
                    SegmentOption(value: "today", label: Words.ui("stats.today")),
                    SegmentOption(value: "7d", label: Words.ui("stats.days", ["n": "7"])),
                    SegmentOption(value: "30d", label: Words.ui("stats.days", ["n": "30"])),
                ], selection: range) { range = $0 }
                    .listRowInsets(EdgeInsets(top: Space.s, leading: Space.l, bottom: Space.s, trailing: Space.l))
                    .listRowBackground(Color.clear)
            }

            if let usage = model.usage {
                if usage.days.isEmpty && usage.months.isEmpty {
                    Section {
                        ContentUnavailableView {
                            Label(Words.ui("stats.empty"), systemImage: "chart.bar")
                        } description: {
                            Text(Words.ui("stats.emptyHint"))
                        }
                    }
                    .listRowBackground(Color.clear)
                } else {
                    Section {
                        totals(usage)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                    }
                    if let s = model.usageSeries, s.range == range {
                        chart(s)
                        ranking(s)
                    }
                    months(usage)
                }
            } else {
                PageLoad(error: model.loadErrors["usage"]) { model.loadUsage(range: range) }
            }
        }
        .linkerList()
        // The range switch right under the title, cards close together.
        .listSectionSpacing(.compact)
        .contentMargins(.top, Space.s, for: .scrollContent)
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("stats.title"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { model.loadUsage(range: range) }
        .onAppear { model.loadUsage(range: range) }
        .onChange(of: range) { _, r in model.loadUsage(range: r) }
    }

    // MARK: Totals

    private func totals(_ u: UsageInfo) -> some View {
        let n = range == "today" ? 1 : range == "7d" ? 7 : 30
        let since = Self.localDate(1 - n)
        let inRange = u.days.filter { $0.date >= since }.reduce((up: Int64(0), down: Int64(0))) { ($0.up + $1.up, $0.down + $1.down) }
        let today = u.days.first { $0.date == Self.localDate() }
        let yesterday = u.days.first { $0.date == Self.localDate(-1) }
        let month = u.months.last
        let second = range == "today" ? yesterday : today
        return HStack(spacing: Space.s) {
            tile(range == "today" ? Words.ui("stats.today") : Words.ui("stats.inRange", ["n": String(n)]), inRange.up + inRange.down)
            tile(Words.ui(range == "today" ? "stats.yesterday" : "stats.today"), (second?.up ?? 0) + (second?.down ?? 0))
            tile(Words.ui("stats.thisMonth"), (month?.up ?? 0) + (month?.down ?? 0))
        }
    }

    private func tile(_ label: String, _ bytes: Int64) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            Text(formatBytes(bytes))
                .font(.lkNumber(.body, weight: .semibold))
                .foregroundStyle(Palette.fg)
                .lineLimit(1)
                .minimumScaleFactor(0.7)
        }
        .card(padding: Space.m)
        .accessibilityElement(children: .combine)
    }

    // MARK: Chart

    /// Download in the accent, upload muted, stacked per hour or day.
    private func chart(_ s: UsageSeries) -> some View {
        Section {
            VStack(alignment: .leading, spacing: Space.m) {
                HStack(alignment: .firstTextBaseline) {
                    Text(Words.ui("stats.all")).font(.lkBodyEmphasis).foregroundStyle(Palette.fg)
                    Text(Words.ui(range == "today" ? "stats.perHour" : "stats.perDay")).font(.lkCaption).foregroundStyle(Palette.muted)
                    Spacer()
                    Text(formatBytes(s.up + s.down)).font(.lkNumber(.caption)).foregroundStyle(Palette.muted)
                }
                Chart {
                    ForEach(Array(zip(s.buckets, s.total).enumerated()), id: \.offset) { _, pair in
                        BarMark(x: .value("t", Self.bucketLabel(pair.0)), y: .value("MB", Double(pair.1.down) / 1_048_576))
                            .foregroundStyle(by: .value("k", Words.ui("ov.download")))
                        BarMark(x: .value("t", Self.bucketLabel(pair.0)), y: .value("MB", Double(pair.1.up) / 1_048_576))
                            .foregroundStyle(by: .value("k", Words.ui("ov.upload")))
                    }
                }
                .chartForegroundStyleScale([Words.ui("ov.download"): accent.color, Words.ui("ov.upload"): Palette.soft])
                .chartLegend(position: .bottom, alignment: .leading)
                .chartXAxis {
                    AxisMarks(values: .automatic(desiredCount: range == "30d" ? 5 : 6)) { _ in
                        AxisValueLabel().font(.caption2).foregroundStyle(Palette.muted)
                    }
                }
                .chartYAxis {
                    AxisMarks(position: .trailing, values: .automatic(desiredCount: 3)) { v in
                        AxisGridLine().foregroundStyle(Palette.line)
                        AxisValueLabel {
                            if let mb = v.as(Double.self) { Text(formatBytes(Int64(mb * 1_048_576))) }
                        }
                        .font(.caption2)
                        .foregroundStyle(Palette.muted)
                    }
                }
                .frame(height: 160)
                .accessibilityLabel(Words.ui("stats.all"))
            }
            .padding(.vertical, Space.xs)
        }
        .panelRows()
    }

    // MARK: Ranking

    /// The lines that used the most in the range, with their share.
    private func ranking(_ s: UsageSeries) -> some View {
        let total = max(1, s.up + s.down)
        return Section {
            if s.items.isEmpty {
                Text(Words.ui("stats.none")).font(.lkBody).foregroundStyle(Palette.muted)
            }
            ForEach(Array(s.items.enumerated()), id: \.offset) { _, it in
                let used = it.up + it.down
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: Space.s) {
                        lineName(it)
                        Spacer(minLength: Space.s)
                        Text(formatBytes(used))
                            .font(.lkNumber(.caption))
                            .foregroundStyle(Palette.fg)
                    }
                    GeometryReader { g in
                        ZStack(alignment: .leading) {
                            Capsule().fill(Palette.fg.opacity(0.06))
                            Capsule().fill(accent.color.opacity(0.7))
                                .frame(width: max(3, g.size.width * CGFloat(Double(used) / Double(total))))
                        }
                    }
                    .frame(height: 4)
                    .accessibilityHidden(true)
                }
                .padding(.vertical, 3)
                .accessibilityElement(children: .combine)
            }
        } header: {
            Text(Words.ui("stats.byLine"))
        }
        .panelRows()
    }

    @ViewBuilder
    private func lineName(_ it: UsageSeriesItem) -> some View {
        if it.other == true {
            Text(Words.ui("stats.other")).font(.lkBody).foregroundStyle(Palette.muted)
        } else if it.name == "DIRECT" || it.name == "REJECT" {
            Text(Words.ui(it.name == "DIRECT" ? "req.viaDirect" : "sites.r.reject")).font(.lkBody).foregroundStyle(Palette.fg)
        } else {
            let r = model.regions[it.name]
            let p = placeOf(it.name, country: r?.country, city: r?.city)
            HStack(spacing: Space.s) {
                FlagView(code: p.code, size: .body)
                Text(model.status?.nicknames?[it.name] ?? p.label)
                    .font(.lkBody)
                    .foregroundStyle(Palette.fg)
                    .lineLimit(1)
            }
        }
    }

    // MARK: Months

    private func months(_ u: UsageInfo) -> some View {
        Section {
            ForEach(u.months.reversed(), id: \.date) { m in
                HStack(spacing: Space.m) {
                    Text(m.date).font(.lkNumber(.subheadline)).foregroundStyle(Palette.fg)
                    Spacer()
                    Text("↓ \(formatBytes(m.down))").font(.lkNumber(.caption)).foregroundStyle(Palette.muted)
                    Text("↑ \(formatBytes(m.up))").font(.lkNumber(.caption)).foregroundStyle(Palette.muted)
                    Text(formatBytes(m.up + m.down))
                        .font(.lkNumber(.caption, weight: .semibold))
                        .foregroundStyle(Palette.fg)
                        .frame(minWidth: 64, alignment: .trailing)
                }
                .accessibilityElement(children: .combine)
            }
        } header: {
            Text(Words.ui("stats.perMonth"))
        }
        .panelRows()
    }

    // MARK: Dates

    /// A day offset from today, local, as 2006-01-02 (Stats.tsx localDate).
    static func localDate(_ offset: Int = 0) -> String {
        let cal = Calendar.current
        let d = cal.date(byAdding: .day, value: offset, to: cal.startOfDay(for: .now)) ?? .now
        let c = cal.dateComponents([.year, .month, .day], from: d)
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    /// 2006-01-02T15 -> 15:00, 2006-01-02 -> 01-02.
    static func bucketLabel(_ b: String) -> String {
        if b.contains("T"), b.count >= 13 {
            return String(b.dropFirst(11).prefix(2)) + ":00"
        }
        return String(b.dropFirst(5))
    }
}
