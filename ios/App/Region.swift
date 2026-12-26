import Foundation

// Where a line is, as web/src/region.ts works it out: from the country (and
// city) Linker measured through the line's real exit IP, else guessed from
// the line's name (flags, ISO codes, English or Chinese place names).

/// The app's language for place names: "zh" (Simplified), "zh-TW"
/// (Traditional) or "en", as the app shows its texts.
enum PlaceLanguage {
    /// Set by Words.useLanguage (screenshot tests).
    static var override: String?

    static var current: String {
        if let override { return override }
        let first = Bundle.main.preferredLocalizations.first ?? "en"
        if first.hasPrefix("zh-Hant") || first == "zh-TW" || first == "zh-HK" { return "zh-TW" }
        if first.hasPrefix("zh") { return "zh" }
        return "en"
    }
}

struct Place {
    /// ISO country code, "" when unknown.
    var code: String
    /// "日本", "Japan", "Japan · Tokyo".
    var place: String
    /// The line's name without flag emoji.
    var label: String
    /// From the line's real exit IP, not guessed from its name.
    var measured: Bool

    /// The country's flag, or a globe when unknown.
    var flag: String { code.isEmpty ? "🌐" : flagEmoji(code) }
}

private struct KnownRegion {
    var code: String
    var zh: String
    var tw: String
    var en: String
    var keys: String
}

private let known: [KnownRegion] = [
    .init(code: "HK", zh: "香港", tw: "香港", en: "Hong Kong", keys: #"🇭🇰|\bhk\b|\bhkg\b|hong ?kong|香港|港"#),
    .init(code: "TW", zh: "台湾", tw: "台灣", en: "Taiwan", keys: #"🇹🇼|\btw\b|\btpe\b|taiwan|hinet|台湾|台灣|台北"#),
    .init(code: "JP", zh: "日本", tw: "日本", en: "Japan", keys: #"🇯🇵|\bjp\b|\bnrt\b|\bhnd\b|\bkix\b|japan|tokyo|osaka|日本|东京|東京|大阪"#),
    .init(code: "SG", zh: "新加坡", tw: "新加坡", en: "Singapore", keys: #"🇸🇬|\bsg\b|singapore|新加坡|狮城"#),
    .init(code: "KR", zh: "韩国", tw: "韓國", en: "Korea", keys: #"🇰🇷|\bkr\b|korea|seoul|韩国|首尔"#),
    .init(code: "US", zh: "美国", tw: "美國", en: "United States", keys: #"🇺🇸|\bus\b|\busa\b|united states|america|los angeles|\bla\b|\blax\b|\bsjc\b|\bsea\b|\bnyc\b|san jose|seattle|new york|dallas|chicago|美国|洛杉矶|硅谷|西雅图|圣何塞"#),
    .init(code: "GB", zh: "英国", tw: "英國", en: "United Kingdom", keys: #"🇬🇧|\buk\b|united kingdom|britain|london|英国|伦敦"#),
    .init(code: "DE", zh: "德国", tw: "德國", en: "Germany", keys: #"🇩🇪|\bde\b|germany|frankfurt|berlin|德国|法兰克福"#),
    .init(code: "FR", zh: "法国", tw: "法國", en: "France", keys: #"🇫🇷|\bfr\b|france|paris|法国|巴黎"#),
    .init(code: "NL", zh: "荷兰", tw: "荷蘭", en: "Netherlands", keys: #"🇳🇱|\bnl\b|netherlands|amsterdam|荷兰"#),
    .init(code: "CA", zh: "加拿大", tw: "加拿大", en: "Canada", keys: #"🇨🇦|\bca\b|canada|toronto|vancouver|加拿大"#),
    .init(code: "AU", zh: "澳大利亚", tw: "澳洲", en: "Australia", keys: #"🇦🇺|\bau\b|australia|sydney|澳大利亚|澳洲|悉尼"#),
    .init(code: "IN", zh: "印度", tw: "印度", en: "India", keys: #"🇮🇳|\bin\b|india|mumbai|印度"#),
    .init(code: "TR", zh: "土耳其", tw: "土耳其", en: "Turkey", keys: #"🇹🇷|\btr\b|turkey|istanbul|土耳其"#),
    .init(code: "RU", zh: "俄罗斯", tw: "俄羅斯", en: "Russia", keys: #"🇷🇺|\bru\b|russia|moscow|俄罗斯"#),
]

private let knownPatterns: [(KnownRegion, NSRegularExpression)] = known.compactMap { r in
    (try? NSRegularExpression(pattern: r.keys, options: [.caseInsensitive])).map { (r, $0) }
}

private let cityZh: [String: String] = [
    "Los Angeles": "洛杉矶", "San Jose": "圣何塞", "Fremont": "弗里蒙特", "Santa Clara": "圣克拉拉", "Seattle": "西雅图",
    "San Francisco": "旧金山", "Dallas": "达拉斯", "Chicago": "芝加哥", "New York City": "纽约", "New York": "纽约",
    "Ashburn": "阿什本", "Miami": "迈阿密", "Phoenix": "凤凰城", "Tokyo": "东京", "Osaka": "大阪", "Singapore": "新加坡",
    "Hong Kong": "香港", "Taipei": "台北", "Taichung": "台中", "Seoul": "首尔", "Frankfurt am Main": "法兰克福",
    "Frankfurt": "法兰克福", "London": "伦敦", "Amsterdam": "阿姆斯特丹", "Paris": "巴黎", "Sydney": "悉尼",
    "Toronto": "多伦多", "Vancouver": "温哥华", "Mumbai": "孟买", "Istanbul": "伊斯坦布尔", "Moscow": "莫斯科",
]

private let cityTW: [String: String] = [
    "Los Angeles": "洛杉磯", "San Jose": "聖荷西", "Fremont": "佛利蒙", "Santa Clara": "聖塔克拉拉", "Seattle": "西雅圖",
    "San Francisco": "舊金山", "Dallas": "達拉斯", "Chicago": "芝加哥", "New York City": "紐約", "New York": "紐約",
    "Ashburn": "阿什本", "Miami": "邁阿密", "Phoenix": "鳳凰城", "Tokyo": "東京", "Osaka": "大阪", "Singapore": "新加坡",
    "Hong Kong": "香港", "Taipei": "台北", "Taichung": "台中", "Seoul": "首爾", "Frankfurt am Main": "法蘭克福",
    "Frankfurt": "法蘭克福", "London": "倫敦", "Amsterdam": "阿姆斯特丹", "Paris": "巴黎", "Sydney": "雪梨",
    "Toronto": "多倫多", "Vancouver": "溫哥華", "Mumbai": "孟買", "Istanbul": "伊斯坦堡", "Moscow": "莫斯科",
]

func flagEmoji(_ code: String) -> String {
    String(String.UnicodeScalarView(code.uppercased().unicodeScalars.compactMap { Unicode.Scalar(0x1F1E6 + $0.value - 65) }))
}

/// A country's name in the app's language.
func countryName(_ code: String, lang: String = PlaceLanguage.current) -> String {
    let up = code.uppercased()
    if let r = known.first(where: { $0.code == up }) {
        return lang == "zh" ? r.zh : lang == "zh-TW" ? r.tw : r.en
    }
    let locale = Locale(identifier: lang == "zh" ? "zh-Hans" : lang == "zh-TW" ? "zh-Hant-TW" : "en")
    return locale.localizedString(forRegionCode: up) ?? up
}

/// Where a line is: measured when Linker checked its exit, else guessed
/// from its name. A name never gives a city.
func placeOf(_ name: String, country: String? = nil, city: String? = nil, lang: String = PlaceLanguage.current) -> Place {
    let stripped = name.unicodeScalars.filter { !(0x1F1E6 ... 0x1F1FF).contains($0.value) }
    let label = String(String.UnicodeScalarView(stripped))
        .split(whereSeparator: \.isWhitespace).joined(separator: " ")
    let shown = label.isEmpty ? name : label
    if let country, country.count == 2, country.allSatisfy(\.isLetter) {
        let c = countryName(country, lang: lang)
        let town = city.map { (lang == "zh" ? cityZh[$0] : lang == "zh-TW" ? cityTW[$0] : nil) ?? $0 } ?? ""
        return Place(code: country.uppercased(), place: !town.isEmpty && town != c ? "\(c) · \(town)" : c, label: shown, measured: true)
    }
    let spaced = name.replacingOccurrences(of: #"[-_|·]"#, with: " ", options: .regularExpression)
    let range = NSRange(spaced.startIndex..., in: spaced)
    if let (r, _) = knownPatterns.first(where: { $0.1.firstMatch(in: spaced, range: range) != nil }) {
        return Place(code: r.code, place: lang == "zh" ? r.zh : lang == "zh-TW" ? r.tw : r.en, label: shown, measured: false)
    }
    let elsewhere = lang == "zh" ? "其他地区" : lang == "zh-TW" ? "其他地區" : "Elsewhere"
    return Place(code: "", place: elsewhere, label: shown, measured: false)
}

/// Latency in three bars: great under 200 ms, ok under 500, slow above.
enum Quality {
    case great, ok, slow, down, unknown

    init(_ d: Delay?) {
        if let e = d?.error, !e.isEmpty { self = .down; return }
        guard let ms = d?.ms else { self = .unknown; return }
        self = ms < 200 ? .great : ms < 500 ? .ok : .slow
    }

    var bars: Int {
        switch self {
        case .great: return 3
        case .ok: return 2
        case .slow: return 1
        default: return 0
        }
    }
}
