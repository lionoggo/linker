package dev.linker.android

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.linker.linkerkit.Manager
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.delay

/**
 * What the screens show, refreshed from the daemon while the app is visible
 * (the daemon pushes nothing; polling stops with the screen).
 */
class AppState(private val manager: Deferred<Manager>) {
    /** The daemon's API, once the daemon has started. */
    private suspend fun api(): LinkerApi = LinkerApi(manager.await())

    var status by mutableStateOf<Status?>(null)
        private set
    var traffic by mutableStateOf<Traffic?>(null)
        private set
    var delays by mutableStateOf<Map<String, Delay>>(emptyMap())
        private set
    var busy by mutableStateOf(false)
        private set
    /** Where nodes measured out (GET /v1/regions) and where they come from. */
    var regions by mutableStateOf<Map<String, Exit>>(emptyMap())
        private set
    var sources by mutableStateOf<Map<String, String>>(emptyMap())
        private set
    /** Each node's kind, "vless · grpc · reality" (policy groups). */
    var nodeKinds by mutableStateOf<Map<String, String>>(emptyMap())
        private set
    var testing by mutableStateOf(false)
        private set
    private var slowAt = 0L
    var error by mutableStateOf<String?>(null)

    suspend fun refresh() {
        val api = api()
        runCatching { api.status() }.onSuccess { status = it }
        if (status?.running == true) {
            runCatching { api.traffic() }.onSuccess { traffic = it }
        } else {
            traffic = null
        }
        runCatching { api.delays() }.onSuccess { delays = it }
        // These change only with the profile or a location check.
        val now = System.currentTimeMillis()
        if (now - slowAt > 30_000) {
            slowAt = now
            runCatching { api.regions() }.onSuccess { regions = it }
            runCatching { api.nodes() }.onSuccess {
                sources = parseSources(it)
                nodeKinds = parseNodeKinds(it)
            }
        }
    }

    /** Tests the latency of these nodes; the results arrive with the delays. */
    suspend fun test(names: List<String>) {
        if (names.isEmpty()) return
        testWith { test(names) }
    }

    /** Tests the latency of a group's members. */
    suspend fun testGroup(group: String) = testWith { testGroup(group) }

    private suspend fun testWith(block: suspend LinkerApi.() -> Unit) {
        if (testing) return
        testing = true
        val api = api()
        runCatching { api.block() }.onFailure { error = it.message }
        runCatching { api.delays() }.onSuccess { delays = it }
        testing = false
    }

    var subscriptions by mutableStateOf<List<Subscription>>(emptyList())
        private set
    var perApp by mutableStateOf(PerApp.Off)
        private set

    suspend fun refreshPerApp() {
        runCatching { api().perApp() }.onSuccess { perApp = it }
    }

    /** The subscription overrides, read only (edited on a computer). */
    var overrides by mutableStateOf<List<Override>>(emptyList())
        private set

    suspend fun refreshSubscriptions() {
        runCatching { api().subscriptions() }.onSuccess { subscriptions = it }
        runCatching { api().overrides() }.onSuccess { overrides = it }
    }

    /** Runs a change and returns its result, or null with the error shown. */
    suspend fun <T> run(block: suspend LinkerApi.() -> T): T? {
        busy = true
        error = null
        val r = runCatching { api().block() }.onFailure { error = it.message }.getOrNull()
        refresh()
        refreshSubscriptions()
        refreshPerApp()
        busy = false
        return r
    }

    /** The request history with these filters, or why it cannot be read. */
    suspend fun requests(state: String?, q: String?): Result<List<Request>> =
        runCatching { api().requests(state, q) }

    /** Apps seen online with their route choice ([] while they cannot be read). */
    suspend fun apps(): List<SeenApp> = runCatching { api().apps() }.getOrDefault(emptyList())

    /** One API call for the AI assistant's screen; it throws ApiException. */
    suspend fun assistantCall(method: String, path: String, body: org.json.JSONObject? = null): org.json.JSONObject =
        api().raw(method, path, body)

    /** Data used, or why it cannot be read. */
    suspend fun usage(): Result<Usage> = runCatching { api().usage() }

    suspend fun usageSeries(by: String, range: String): Result<UsageSeries> = runCatching { api().usageSeries(by, range) }

    /** The rules, or null while they cannot be read. */
    suspend fun rules(): RuleList? = runCatching { api().rules() }.getOrNull()

    /** The modules, or null while they cannot be read. */
    suspend fun modules(): List<Module>? = runCatching { api().modules() }.getOrNull()

    /**
     * The accent colour just chosen here, shown at once while Linker saves
     * it (the status may still say the old one); null otherwise.
     */
    var choosingAccent by mutableStateOf<String?>(null)
        private set

    /** Saves the accent colour in Linker (it keeps it, docs/appearance.md); on failure the old one comes back. */
    suspend fun chooseAccent(id: String) {
        choosingAccent = id
        error = null
        runCatching { api().setAccent(id) }.onFailure { error = it.message }
        refresh()
        choosingAccent = null
    }

    /** Refreshes every second until cancelled (the screen went away). */
    suspend fun poll() {
        while (true) {
            if (!busy) refresh()
            delay(1000)
        }
    }

    /** Runs a change, shows its error, then refreshes. */
    suspend fun act(block: suspend LinkerApi.() -> Unit) {
        busy = true
        error = null
        runCatching { api().block() }.onFailure { error = it.message }
        refresh()
        busy = false
    }
}
