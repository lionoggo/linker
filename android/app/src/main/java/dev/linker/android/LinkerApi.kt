package dev.linker.android

import dev.linker.linkerkit.Manager
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

/**
 * The daemon's HTTP API (docs/api.md), called in process through
 * Manager.call: no port, nothing other apps can reach.
 */
class LinkerApi(private val manager: Manager) {
    private suspend fun call(method: String, path: String, body: JSONObject? = null): JSONObject =
        withContext(Dispatchers.IO) {
            val r = manager.call(method, path, body?.toString()?.toByteArray())
            val json = if (r.body.isEmpty()) JSONObject() else JSONObject(String(r.body))
            if (r.status !in 200..299) {
                // Errors are {"code", "message", "suggestion", "retryable"}.
                throw ApiException(json.optString("message", "HTTP ${r.status}"), json.optString("code"), json.optString("reason_code"))
            }
            json
        }

    suspend fun status(): Status = Status.parse(call("GET", "/v1/status"))

    /** Any call, for screens that read the answer themselves (the AI assistant). */
    suspend fun raw(method: String, path: String, body: JSONObject? = null): JSONObject = call(method, path, body)

    suspend fun traffic(): Traffic = Traffic.parse(call("GET", "/v1/traffic"))

    suspend fun delays(): Map<String, Delay> = parseDelays(call("GET", "/v1/delays"))

    suspend fun start() = call("POST", "/v1/core/start", JSONObject())

    suspend fun stop() = call("POST", "/v1/core/stop")

    suspend fun setMode(mode: String) = call("POST", "/v1/mode", JSONObject().put("mode", mode))

    suspend fun select(group: String, member: String) =
        call("POST", "/v1/groups/select", JSONObject().put("group", group).put("member", member))

    /** Adds a group that picks the fastest line to the main group, without choosing it. */
    suspend fun addAutoGroup(name: String) = call("POST", "/v1/groups/add-auto", JSONObject().put("name", name))

    suspend fun regions(): Map<String, Exit> = parseRegions(call("GET", "/v1/regions"))

    /** GET /v1/nodes, for where nodes come from and their kinds (parseSources, parseNodeKinds). */
    suspend fun nodes(): JSONObject = call("GET", "/v1/nodes")

    /** The request history, newest first; state is active, closed or failed. */
    suspend fun requests(state: String? = null, q: String? = null, limit: Int = 200): List<Request> {
        val params = buildList {
            state?.let { add("state=$it") }
            q?.takeIf { it.isNotBlank() }?.let { add("q=" + java.net.URLEncoder.encode(it, "UTF-8")) }
            add("limit=$limit")
        }
        return parseRequests(call("GET", "/v1/requests?" + params.joinToString("&")))
    }

    /** Closes one connection, or every connection when id is null. */
    suspend fun closeConnection(id: String?) =
        call("POST", "/v1/connections/close", if (id != null) JSONObject().put("id", id) else JSONObject().put("all", true))

    suspend fun subscriptions(): List<Subscription> = withContext(Dispatchers.IO) {
        // A JSON array, unlike the other answers.
        val r = manager.call("GET", "/v1/subscriptions", null)
        if (r.status !in 200..299) throw ApiException("HTTP ${r.status}", "")
        parseSubscriptions(JSONArray(String(r.body)))
    }

    /** Adds a subscription and fetches it at once. */
    /**
     * Adds and fetches a subscription. Its lines join [group] (the main
     * one), and it updates every 12 hours, as on the desktop and iOS; the
     * daemon picks one of its lines when the group had none.
     */
    suspend fun addSubscription(name: String, url: String, group: String) =
        call(
            "POST", "/v1/subscriptions/add",
            JSONObject().put("name", name).put("url", url).put("group", group).put("interval", "12h").put("update", true),
        )

    /** Updates the named subscriptions, or all of them. */
    suspend fun updateSubscriptions(names: List<String>? = null) =
        call("POST", "/v1/subscriptions/update", JSONObject().apply { names?.let { put("names", JSONArray(it)) } })

    suspend fun removeSubscription(name: String) =
        call("POST", "/v1/subscriptions/remove", JSONObject().put("names", JSONArray(listOf(name))))

    /** Imports share links, base64 or Clash YAML lines; returns how many were added. */
    suspend fun importNodes(text: String): Int =
        call("POST", "/v1/nodes/import", JSONObject().put("text", text)).optJSONArray("imported")?.length() ?: 0

    suspend fun perApp(): PerApp = PerApp.fromSettings(call("GET", "/v1/settings"))

    /** Replaces the per-app VPN (PATCH /v1/settings changes only it). */
    suspend fun setPerApp(p: PerApp) =
        call("PATCH", "/v1/settings", JSONObject().put("android", JSONObject().put("per_app", p.mode).put("apps", JSONArray(p.apps))))

    /** Apps seen online, by package (GET /v1/apps), with their route choice. */
    suspend fun apps(): List<SeenApp> = parseApps(call("GET", "/v1/apps"))

    /**
     * How one app's traffic goes (POST /v1/apps/route): follow, auto,
     * direct, a country code or node:<name>. The app is its package; one
     * not seen yet is routed by it all the same.
     */
    suspend fun routeApp(pkg: String, via: String) =
        call("POST", "/v1/apps/route", JSONObject().put("name", pkg).put("matches", JSONArray(listOf(pkg))).put("via", via))

    /** Data used per day and month (GET /v1/stats). */
    suspend fun usage(days: Int = 31): Usage = Usage.parse(call("GET", "/v1/stats?days=$days"))

    /** Data used over time by app or line (GET /v1/stats/series); range is today, 7d or 30d. */
    suspend fun usageSeries(by: String, range: String): UsageSeries =
        UsageSeries.parse(call("GET", "/v1/stats/series?by=$by&range=$range"))

    /** Sets the UI's accent colour, which Linker keeps (docs/appearance.md). */
    suspend fun setAccent(accent: String) =
        call("PATCH", "/v1/settings", JSONObject().put("accent", accent))

    /** Tests latency of the named nodes (or a group's members). */
    suspend fun test(names: List<String>) =
        call("POST", "/v1/test", JSONObject().put("names", JSONArray(names)))

    /** The rules in match order (read only). */
    suspend fun rules(): RuleList = parseRuleList(call("GET", "/v1/rules"))

    /** The subscription overrides in the order they apply (read only; never with secrets). */
    suspend fun overrides(): List<Override> = parseOverrides(call("GET", "/v1/overrides"))

    /** The modules in the order they apply (read only; addresses masked). */
    suspend fun modules(): List<Module> = parseModules(call("GET", "/v1/modules"))

    /** Tests latency of every member of a group. */
    suspend fun testGroup(group: String) =
        call("POST", "/v1/test", JSONObject().put("group", group))
}

class ApiException(message: String, val code: String, val reasonCode: String = "") : Exception(message)
