package dev.linker.android

import org.json.JSONObject

// The Apps page (the desktop's web/src/pages/Apps.tsx) apart from the
// screen: which apps it lists and in what order, and how a route choice
// reads. The daemon names apps by package on Android (GET /v1/apps).

/** One app the daemon has seen online: its package, its route choice and the line it last used. */
data class SeenApp(val pkg: String, val route: String, val via: String?)

fun parseApps(o: JSONObject): List<SeenApp> = o.optJSONArray("apps").objects().map {
    SeenApp(
        pkg = it.optString("match").ifEmpty { it.optString("name") },
        route = it.optString("route", "follow").ifEmpty { "follow" },
        via = it.optString("via").ifEmpty { null },
    )
}

/** A row of the Apps page. */
data class AppRow(
    val pkg: String,
    val label: String,
    /** follow, auto, direct, proxy, a country code, node:<name> or custom. */
    val route: String,
    /** The node (or DIRECT) its last connection used, when seen online. */
    val via: String?,
    val seen: Boolean,
)

/**
 * The apps to list: those with a launcher entry and those seen online,
 * once each. Apps with a choice of their own come first, then those seen
 * online, then the rest; each part by name.
 */
fun appRows(seen: List<SeenApp>, installed: List<Pair<String, String>>, labelOf: (String) -> String?, self: String): List<AppRow> {
    val byPkg = seen.filter { it.pkg != self }.associateBy { it.pkg }
    val rows = linkedMapOf<String, AppRow>()
    for ((pkg, label) in installed) {
        val s = byPkg[pkg]
        rows[pkg] = AppRow(pkg, label, s?.route ?: "follow", s?.via, s != null)
    }
    for (s in byPkg.values) {
        if (s.pkg !in rows) rows[s.pkg] = AppRow(s.pkg, labelOf(s.pkg) ?: s.pkg, s.route, s.via, true)
    }
    return rows.values.sortedWith(
        compareBy<AppRow>({ it.route == "follow" || it.route == "proxy" }, { !it.seen }, { it.label.lowercase() }, { it.pkg }),
    )
}

/** Rows whose name or package contains the search. */
fun searchApps(rows: List<AppRow>, query: String): List<AppRow> {
    val q = query.trim().lowercase()
    if (q.isEmpty()) return rows
    return rows.filter { q in it.label.lowercase() || q in it.pkg.lowercase() }
}

/** How a route choice reads, before words: which kind it is and its subject. */
sealed interface RouteKind {
    data object Follow : RouteKind
    data object Fastest : RouteKind
    data object Direct : RouteKind
    data class Country(val code: String) : RouteKind
    data class Line(val node: String) : RouteKind
    data object Custom : RouteKind
}

fun routeKind(route: String): RouteKind = when {
    route == "follow" || route == "proxy" || route.isEmpty() -> RouteKind.Follow
    route == "auto" -> RouteKind.Fastest
    route == "direct" -> RouteKind.Direct
    route.startsWith("node:") -> RouteKind.Line(route.removePrefix("node:"))
    Regex("^[A-Z]{2}$").matches(route) -> RouteKind.Country(route)
    else -> RouteKind.Custom
}
