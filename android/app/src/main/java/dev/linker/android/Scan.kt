package dev.linker.android

import java.net.URLDecoder

/** What a scanned QR code holds, for adding lines (Settings, the first-run guide). */
sealed interface Scanned {
    /** A subscription address: added like a pasted one (it still needs a name). */
    data class Subscription(val url: String) : Scanned

    /** Share links (vless://, ss://, ...) or a config: imported as lines. */
    data class Lines(val text: String) : Scanned

    /** Something else: a web page's QR code, a Wi-Fi network, text. */
    data object Unknown : Scanned
}

private val shareLink = Regex("^[a-z][a-z0-9+.-]*://\\S+", RegexOption.IGNORE_CASE)

/**
 * Sorts a scanned text as the import dialog does: an http(s) address is a
 * subscription, share links are lines. Clash's "install config" links
 * (clash://install-config?url=...) carry a subscription address.
 */
fun classifyScan(raw: String): Scanned {
    val text = raw.trim()
    if (text.isEmpty()) return Scanned.Unknown
    if (looksLikeSubscription(text)) return Scanned.Subscription(text)
    if (text.startsWith("clash://install-config", ignoreCase = true) || text.startsWith("clashmeta://install-config", ignoreCase = true)) {
        val url = text.substringAfter('?', "").split('&')
            .firstOrNull { it.startsWith("url=") }
            ?.let { runCatching { URLDecoder.decode(it.removePrefix("url="), "UTF-8") }.getOrNull() }
        return if (url != null && looksLikeSubscription(url)) Scanned.Subscription(url) else Scanned.Unknown
    }
    val lines = text.lines().map { it.trim() }.filter { it.isNotEmpty() }
    if (lines.isNotEmpty() && lines.all { shareLink.matches(it) && !it.startsWith("http", ignoreCase = true) }) return Scanned.Lines(text)
    // A Clash config's proxies section, as the import dialog accepts.
    if (text.contains("proxies:") || text.contains("type:") && text.contains("server:")) return Scanned.Lines(text)
    // A sing-box config (or its outbounds), JSON.
    if ((text.startsWith("{") || text.startsWith("[")) && (text.contains("\"outbounds\"") || text.contains("\"endpoints\"") || text.contains("\"type\"") && text.contains("\"server\""))) return Scanned.Lines(text)
    return Scanned.Unknown
}
