import Foundation
@testable import Linker

/// Fixture data for the screenshots, as Linker's API would send it (JSON
/// in snake case, decoded as the app decodes it).
enum Fixtures {
    static func decode<T: Decodable>(_ json: String, as type: T.Type = T.self) -> T {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        do {
            return try d.decode(T.self, from: Data(json.utf8))
        } catch {
            fatalError("fixture \(T.self): \(error)")
        }
    }

    static let now = ISO8601DateFormatter().string(from: .now)

    /// The same six lines as the desktop screenshot in docs/assets (the
    /// README hero shows both): Japan 2, Hong Kong, Singapore, United
    /// States, Germany.
    static let lines = [
        "🇯🇵 Tokyo 01", "🇯🇵 Tokyo 02", "🇭🇰 Hong Kong 01", "🇸🇬 Singapore 01", "🇺🇸 Los Angeles 01", "🇩🇪 Frankfurt 01",
    ]

    /// Lines whose names share a long start and differ at the end, as some
    /// providers name them (V2EX #346).
    static let longLines = (1 ... 6).map { "🇯🇵 Japan Tokyo Premium IEPL Dedicated Line Netflix Disney ChatGPT Unlock Low Latency 0\($0) x\($0).0" }

    static func status(running: Bool, mode: String = "rule", nodes: Int = 6, error: String? = nil, auto: Bool = true,
                       lines: [String] = Fixtures.lines) -> Status {
        let members = ((auto ? ["Auto"] : []) + lines + ["DIRECT"]).map { "\"\($0)\"" }.joined(separator: ",")
        let autoMembers = lines.map { "\"\($0)\"" }.joined(separator: ",")
        let err = error.map { #", "last_error": "\#($0)""# } ?? ""
        let autoGroup = auto ? #"{"name": "Auto", "type": "url-test", "members": [\#(autoMembers)], "selected": "\#(lines[0])", "now": "\#(lines[0])"},"# : ""
        return decode("""
        {"running": \(running), "mode": "\(mode)", "nodes": \(nodes), "accent": "mist"\(err),
         "groups": [
           {"name": "Proxy", "type": "select", "members": [\(members)], "selected": "\(lines[0])", "now": "\(lines[0])"},
           \(autoGroup)
           {"name": "Streaming", "type": "select", "members": ["Proxy", "\(lines[4])", "DIRECT"], "selected": "Proxy", "now": "\(lines[0])"}
         ]}
        """)
    }

    /// The automatic group Linker makes (a smart group), moved by a speed
    /// test: the core's reason, as the daemon sends it.
    static func switched(mode: String = "rule") -> Status {
        let members = lines.map { "\"\($0)\"" }.joined(separator: ",")
        let scores = lines.enumerated().map { i, n -> String in
            "\"\(n)\": {\"score\": \(94 - 7 * i), \"success_rate\": 1, \"latency_ms\": \(46 + 13 * i), \"samples\": \(i == 5 ? 0 : 12)}"
        }.joined(separator: ",")
        return decode("""
        {"running": true, "mode": "\(mode)", "nodes": 6, "accent": "mist",
         "groups": [
           {"name": "Proxy", "type": "select", "members": ["Auto", \(members), "DIRECT"], "selected": "Auto", "now": "\(lines[4])"},
           {"name": "Auto", "type": "smart", "members": [\(members)], "selected": "\(lines[4])", "now": "\(lines[4])",
            "scores": {\(scores)},
            "last_switch": {"from": "\(lines[0])", "to": "\(lines[4])", "reason": "\(lines[4]) was fastest in a speed test (\(lines[4]) 98 ms, \(lines[0]) 346 ms)", "at": "\(now)"}}
         ]}
        """)
    }

    static let noLines: Status = decode("""
    {"running": false, "mode": "rule", "nodes": 0, "accent": "mist",
     "groups": [{"name": "Proxy", "type": "select", "members": ["DIRECT"], "selected": "DIRECT"}]}
    """)

    static func traffic(running: Bool, up: Int = 3_072, down: Int = 649_216) -> Traffic {
        let points = (0 ..< 60).map { i -> String in
            let down = running ? Int(1_200_000 + 900_000 * sin(Double(i) / 6) + Double((i * 7919) % 400_000)) : 0
            let up = running ? Int(160_000 + 90_000 * cos(Double(i) / 5)) : 0
            return "{\"up\": \(max(up, 0)), \"down\": \(max(down, 0))}"
        }.joined(separator: ",")
        return decode("""
        {"running": \(running), "up_bps": \(running ? up : 0), "down_bps": \(running ? down : 0),
         "up_total": 41628467, "down_total": 1825361100, "connections": 23, "history": [\(points)]}
        """)
    }

    static let delays = delaysFor(lines)

    static func delaysFor(_ lines: [String]) -> [String: Delay] {
        let ms = [46, 58, 71, 94, 168, 212]
        var out: [String: Delay] = [:]
        for (i, name) in lines.enumerated() {
            out[name] = Delay(name: name, ms: ms[i], error: nil, at: now, errorCode: nil)
        }
        return out
    }

    static let regions: [String: RegionInfo] = {
        let places: [(String, String)] = [("JP", "Tokyo"), ("JP", "Tokyo"), ("HK", "Hong Kong"), ("SG", "Singapore"), ("US", "Los Angeles"),
                                          ("DE", "Frankfurt am Main")]
        var out: [String: RegionInfo] = [:]
        for (i, name) in lines.enumerated() {
            out[name] = RegionInfo(country: places[i].0, city: places[i].1, ip: "203.0.113.\(10 + i)")
        }
        return out
    }()

    static let nodes: [String: NodeBrief] = {
        var out: [String: NodeBrief] = [:]
        for (i, name) in lines.enumerated() {
            out[name] = decode("""
            {"name": "\(name)", "type": "\(i % 3 == 0 ? "vless" : "trojan")", "source": "\(i < 5 ? "subscription:Coastline" : "profile")",
             "transport": {"type": "\(i % 2 == 0 ? "grpc" : "ws")"}}
            """)
        }
        return out
    }()

    static let subscriptions: [SubscriptionInfo] = decode("""
    [{"name": "Coastline", "url": "https://sub.example.com/api/v1/client/abc", "interval": "12h0m0s", "nodes": 5, "updated_at": "\(now)",
      "usage": {"used": 64000000000, "total": 200000000000, "remaining": 136000000000, "expire": "2027-03-01T00:00:00Z", "days_left": 73}},
     {"name": "Backup", "url": "https://backup.example.net/link", "interval": "24h0m0s", "nodes": 1, "updated_at": "\(now)",
      "last_error": "fetch: 403 Forbidden", "last_error_code": "sub.http", "last_error_args": {"status": "403"}, "failures": 2}]
    """)

    static let requests: [RequestEntry] = decode("""
    [{"id": "1", "host": "api.openai.com", "rule": "GEOSITE,category-ai-!cn", "chain": ["Proxy", "Auto", "🇯🇵 Tokyo 01"], "upload": 18200, "download": 412000, "active": true, "dest_port": "443", "network": "tcp", "start": "\(now)"},
     {"id": "2", "host": "www.youtube.com", "rule": "GEOSITE,youtube", "chain": ["Streaming", "🇺🇸 Los Angeles 01"], "upload": 82000, "download": 48200000, "active": true, "dest_port": "443", "network": "tcp", "start": "\(now)"},
     {"id": "3", "host": "www.baidu.com", "rule": "GEOSITE,cn", "chain": ["DIRECT"], "upload": 4200, "download": 91000, "active": false, "dest_port": "443", "network": "tcp", "start": "\(now)", "end": "\(now)"},
     {"id": "4", "host": "ads.example.com", "rule": "GEOSITE,category-ads-all", "chain": ["REJECT"], "upload": 0, "download": 0, "active": false, "start": "\(now)", "end": "\(now)"},
     {"id": "5", "host": "github.com", "rule": "DOMAIN-SUFFIX,github.com", "chain": ["Proxy", "Auto", "🇯🇵 Tokyo 01"], "upload": 9100, "download": 120000, "error": "dial tcp: i/o timeout", "start": "\(now)", "end": "\(now)"}]
    """)

    static let sites: SitesInfo = decode("""
    {"categories": [
       {"id": "ai", "route": "auto"}, {"id": "google", "route": "proxy"}, {"id": "streaming", "route": "US"},
       {"id": "social", "route": "off"}, {"id": "telegram", "route": "off"}, {"id": "github", "route": "proxy"},
       {"id": "microsoft", "route": "off"}, {"id": "apple", "route": "direct"}, {"id": "games", "route": "off"},
       {"id": "ads", "route": "reject"}, {"id": "cn", "route": "direct"}],
     "sites": [{"domain": "openai.com", "route": "JP"}, {"domain": "bank.example.cn", "exact": true, "route": "direct"}],
     "lists": [{"name": "Telegram IPs", "url": "https://example.com/telegram.list", "rules": 128, "updated_at": "\(now)", "route": "proxy"}],
     "final": {"route": "proxy"}}
    """)

    static let rules: [RuleInfo] = decode("""
    [{"type": "DOMAIN-SUFFIX", "value": "openai.com", "policy": "🇯🇵 Tokyo 01", "line": "DOMAIN-SUFFIX,openai.com", "source": "site"},
     {"type": "GEOSITE", "value": "category-ai-!cn", "policy": "Auto", "line": "GEOSITE,category-ai-!cn", "source": "category"},
     {"type": "GEOSITE", "value": "cn", "policy": "DIRECT", "line": "GEOSITE,cn", "source": "category"},
     {"type": "MATCH", "policy": "Proxy", "line": "MATCH", "source": "final"}]
    """)
}

// The AI assistant: its settings, and a chat with a tool step, a reply and
// a card (pending, or applied).
extension Fixtures {
    static func assistantInfo(ready: Bool) -> AssistantInfo {
        decode("""
        {"enabled": true, "provider": "anthropic", "model": "claude-sonnet-5-5", "key_set": \(ready), "ready": \(ready),
         "usage": {"input": 0, "output": 0},
         "models": [
           {"provider": "anthropic", "id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "input_usd_mtok": 2, "output_usd_mtok": 10, "default": true},
           {"provider": "anthropic", "id": "claude-opus-5-5", "name": "Claude Opus 5.5", "input_usd_mtok": 4, "output_usd_mtok": 20},
           {"provider": "anthropic", "id": "claude-haiku-5-5", "name": "Claude Haiku 5.5", "input_usd_mtok": 0.1, "output_usd_mtok": 0.5}
         ]}
        """)
    }

    static func assistantChat(applied: Bool) -> [AssistantEvent] {
        let status = applied ? "applied" : "pending"
        var events: [AssistantEvent] = decode("""
        [
         {"id": 1, "seq": 1, "type": "user", "text": "Why does github.com go through Tokyo? Send it direct."},
         {"id": 2, "seq": 2, "type": "text", "text": "Let me check where it goes."},
         {"id": 3, "seq": 3, "type": "tool", "tool": {"name": "explain_route", "status": "ok"}},
         {"id": 4, "seq": 4, "type": "proposal", "proposal": {
           "id": "p-1", "tool": "add_rule", "class": "change", "title": "rule added at 0",
           "title_code": "rule.added", "title_args": {"pos": "0", "rule": "DOMAIN-SUFFIX,github.com,DIRECT"},
           "preview": {"changes": [{"action": "add", "kind": "rule", "name": "DOMAIN-SUFFIX,github.com,DIRECT"}]},
           "dry_run": true, "status": "\(status)"}},
         {"id": 5, "seq": 5, "type": "text", "text": "**Your rules** send github.com through *Proxy* (rule 12, GEOSITE,github), which uses Tokyo 01 now. Apply the card to send it direct: it adds one rule at the top, and Undo puts it back."}
        ]
        """)
        if applied {
            events.append(decode("""
            {"id": 6, "seq": 6, "type": "note", "code": "assistant.applied"}
            """))
        }
        return events
    }

    /// Data usage: 31 days and three months, and a week's series by line.
    static let usage: UsageInfo = {
        let days = (0 ..< 31).map { i -> String in
            let date = DataUsageView.localDate(i - 30)
            let down = 300_000_000 + (i * 7919 % 9) * 120_000_000
            let up = down / 12
            return "{\"date\": \"\(date)\", \"up\": \(up), \"down\": \(down)}"
        }.joined(separator: ",")
        let month = String(DataUsageView.localDate().prefix(7))
        return decode("""
        {"days": [\(days)],
         "months": [{"date": "2026-10", "up": 1800000000, "down": 21000000000},
                    {"date": "2026-11", "up": 2100000000, "down": 26500000000},
                    {"date": "\(month)", "up": 1400000000, "down": 17200000000}]}
        """)
    }()

    static let usageSeries: UsageSeries = {
        let buckets = (0 ..< 7).map { "\"\(DataUsageView.localDate($0 - 6))\"" }.joined(separator: ",")
        let points = (0 ..< 7).map { i in "{\"up\": \(60_000_000 + i * 9_000_000), \"down\": \(700_000_000 + (i * 37 % 5) * 210_000_000)}" }.joined(separator: ",")
        let series = "[" + points + "]"
        return decode("""
        {"by": "line", "range": "7d", "buckets": [\(buckets)], "total": \(series), "up": 620000000, "down": 7400000000,
         "items": [
           {"name": "🇯🇵 Tokyo 01", "up": 310000000, "down": 3900000000, "series": \(series)},
           {"name": "🇺🇸 Los Angeles 01", "up": 140000000, "down": 1700000000, "series": \(series)},
           {"name": "DIRECT", "up": 90000000, "down": 1100000000, "series": \(series)},
           {"name": "🇭🇰 Hong Kong 01", "up": 50000000, "down": 480000000, "series": \(series)},
           {"name": "other", "other": true, "up": 30000000, "down": 220000000, "series": \(series)}]}
        """)
    }()
}
