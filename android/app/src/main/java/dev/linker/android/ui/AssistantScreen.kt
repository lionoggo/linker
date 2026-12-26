package dev.linker.android.ui

import android.annotation.SuppressLint
import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import dev.linker.android.ApiException
import dev.linker.android.AppState
import dev.linker.android.R
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.util.Locale

/*
 * The AI assistant on Android (docs/assistant.md): the desktop's AI
 * assistant page, from Settings. The assistant reads Linker with its tools;
 * every change it suggests is a card the person applies. Words are the
 * desktop's (asst.*, copied by android/scripts/strings-from-i18n.mjs).
 */

private data class AsstInfo(val ready: Boolean, val provider: String, val model: String, val baseUrl: String, val keySet: Boolean, val models: List<AsstModel>, val store: String = "")

private data class AsstModel(val id: String, val name: String, val input: Double, val output: Double, val default: Boolean)

private data class AsstChange(val action: String, val name: String)

private data class AsstProposal(
    val id: String,
    val destructive: Boolean,
    val title: String,
    val titleCode: String,
    val titleArgs: Map<String, String>,
    val changes: List<AsstChange>,
    val warnings: List<String>,
    val dryRun: Boolean,
    val untrusted: Boolean,
    val status: String,
    val error: String,
)

private data class AsstEvent(
    val id: Int,
    val seq: Int,
    val type: String,
    val text: String,
    val tool: String,
    val toolStatus: String,
    val proposal: AsstProposal?,
    val code: String,
    val message: String,
)

private fun parseInfo(j: JSONObject): AsstInfo {
    val models = j.optJSONArray("models")
    return AsstInfo(
        ready = j.optBoolean("ready"),
        provider = j.optString("provider"),
        model = j.optString("model"),
        baseUrl = j.optString("base_url"),
        keySet = j.optBoolean("key_set"),
        store = j.optString("store"),
        models = (0 until (models?.length() ?: 0)).map { i ->
            val m = models!!.getJSONObject(i)
            AsstModel(m.optString("id"), m.optString("name"), m.optDouble("input_usd_mtok", 0.0), m.optDouble("output_usd_mtok", 0.0), m.optBoolean("default"))
        },
    )
}

private fun parseProposal(p: JSONObject): AsstProposal {
    val preview = p.optJSONObject("preview")
    val changes = preview?.optJSONArray("changes")
    val warnings = preview?.optJSONArray("warnings")
    return AsstProposal(
        id = p.optString("id"),
        destructive = p.optString("class") == "destructive",
        title = p.optString("title"),
        titleCode = p.optString("title_code"),
        titleArgs = p.optJSONObject("title_args")?.let { a -> a.keys().asSequence().associateWith { a.optString(it) } } ?: emptyMap(),
        changes = (0 until (changes?.length() ?: 0)).map { i -> changes!!.getJSONObject(i).let { AsstChange(it.optString("action"), it.optString("name")) } },
        warnings = (0 until (warnings?.length() ?: 0)).map { i -> warnings!!.optString(i) },
        dryRun = p.optBoolean("dry_run"),
        untrusted = p.optBoolean("untrusted"),
        status = p.optString("status"),
        error = p.optJSONObject("error")?.optString("message").orEmpty(),
    )
}

private fun parseEvent(e: JSONObject): AsstEvent = AsstEvent(
    id = e.optInt("id"),
    seq = e.optInt("seq"),
    type = e.optString("type"),
    text = e.optString("text"),
    tool = e.optJSONObject("tool")?.optString("name").orEmpty(),
    toolStatus = e.optJSONObject("tool")?.optString("status").orEmpty(),
    proposal = e.optJSONObject("proposal")?.let(::parseProposal),
    code = e.optString("code"),
    message = e.optString("message"),
)

/** A shared text by its resource name, or null when the app has none. */
@SuppressLint("DiscouragedApi")
private fun named(context: Context, name: String, vararg args: Any): String? {
    val id = context.resources.getIdentifier(name, "string", context.packageName)
    if (id == 0) return null
    // getString(id, *args) formats even with no args, and a text with %1$s
    // then throws (an error card took the app down, #398). Without args read
    // the text as it is; a text that needs values this caller does not have
    // gives way to the daemon's own words.
    if (args.isEmpty()) {
        val raw = context.getString(id)
        return if (raw.contains("%1\$")) null else raw
    }
    return try {
        context.getString(id, *args)
    } catch (_: java.util.IllegalFormatException) {
        null
    }
}

// A card's title: past tense once applied; until then what Apply will do
// (as on the desktop's card: proposedText in web/src/errors.ts).
private fun proposalTitle(context: Context, p: AsstProposal): String {
    val past = if (p.titleCode.isNotEmpty()) filled(context, "chg_" + p.titleCode.replace('.', '_'), p.titleArgs) ?: p.title else p.title
    if (p.status == "applied") return past
    var code = p.titleCode
    if ((code == "rule.added" || code == "rule.added_replacing") && p.titleArgs["pos"] == "0") code += "_top"
    if (code.isNotEmpty()) {
        filled(context, "asst_will_" + code.replace('.', '_'), p.titleArgs)?.let { return it }
    }
    return context.getString(R.string.asst_will_other, past)
}

// filled is the text named res with the named arguments it takes (their
// names come with it, as res__args), or null without one of them.
private fun filled(context: Context, res: String, args: Map<String, String>): String? {
    val names = named(context, res + "__args")?.split(',')?.filter { it.isNotEmpty() } ?: emptyList()
    if (!names.all { it in args }) return null
    return named(context, res, *names.map { args.getValue(it) }.toTypedArray())
}

// markdown is the little Markdown the assistant writes (as the desktop's
// Markdownish): **bold**, *italic*, `code`, and "- " list items.
private fun markdown(text: String, codeBg: Color): AnnotatedString = buildAnnotatedString {
    text.lines().forEachIndexed { i, raw ->
        if (i > 0) append('\n')
        var line = raw
        val bullet = Regex("""^(\s*)[-*] (.*)$""").find(line)
        if (bullet != null) {
            append(bullet.groupValues[1] + "• ")
            line = bullet.groupValues[2]
        }
        var k = 0
        while (k < line.length) {
            when {
                line.startsWith("**", k) && line.indexOf("**", k + 2) > k + 2 -> {
                    val end = line.indexOf("**", k + 2)
                    withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(line.substring(k + 2, end)) }
                    k = end + 2
                }
                line[k] == '`' && line.indexOf('`', k + 1) > k + 1 -> {
                    val end = line.indexOf('`', k + 1)
                    withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBg)) { append(line.substring(k + 1, end)) }
                    k = end + 1
                }
                line[k] == '*' && k + 1 < line.length && line[k + 1] != ' ' && line.indexOf('*', k + 1) > k + 1 -> {
                    val end = line.indexOf('*', k + 1)
                    withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { append(line.substring(k + 1, end)) }
                    k = end + 1
                }
                else -> {
                    append(line[k])
                    k++
                }
            }
        }
    }
}

private fun lang(): String {
    val l = Locale.getDefault()
    if (l.language != "zh") return "en"
    return if (l.script == "Hant" || l.country in listOf("TW", "HK", "MO")) "zh-TW" else "zh"
}

@Composable
fun AssistantScreen(state: AppState, onBack: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val c = linkerColors
    var info by remember { mutableStateOf<AsstInfo?>(null) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var settings by rememberSaveable { mutableStateOf(false) }
    val prefs = remember { context.getSharedPreferences("assistant", Context.MODE_PRIVATE) }
    var conversation by rememberSaveable { mutableStateOf(prefs.getString("conversation", "").orEmpty()) }
    val events = remember { mutableStateMapOf<Int, AsstEvent>() }
    var seq by remember { mutableStateOf(0) }
    var running by remember { mutableStateOf(false) }
    var follow by remember { mutableStateOf(0) }
    var handles by remember { mutableStateOf(0) }
    var text by rememberSaveable { mutableStateOf("") }

    suspend fun load() {
        runCatching { parseInfo(state.assistantCall("GET", "/v1/assistant")) }
            .onSuccess { info = it; loadError = null }
            .onFailure { loadError = it.message }
    }

    fun setConversation(id: String) {
        conversation = id
        prefs.edit().putString("conversation", id).apply()
        events.clear()
        seq = 0
        running = false
    }

    LaunchedEffect(Unit) { load() }

    // Read the conversation, then wait for changes while an answer is
    // written (the long poll: at most 20 s per call).
    LaunchedEffect(conversation, follow) {
        if (conversation.isEmpty()) return@LaunchedEffect
        var first = true
        while (isActive) {
            try {
                val wait = if (first) 0 else 20
                val j = state.assistantCall("GET", "/v1/assistant/conversations/$conversation?after=$seq&wait=$wait")
                first = false
                val list = j.optJSONArray("events")
                for (i in 0 until (list?.length() ?: 0)) {
                    val e = parseEvent(list!!.getJSONObject(i))
                    events[e.id] = e
                }
                seq = maxOf(seq, j.optInt("seq"))
                running = j.optBoolean("running")
                if (!running) {
                    load()
                    break
                }
            } catch (e: ApiException) {
                if (e.code == "not_found") {
                    setConversation("")
                    break
                }
                delay(2000)
            } catch (e: Exception) {
                delay(2000)
            }
        }
    }

    fun send(message: String) {
        val m = message.trim()
        if (m.isEmpty() || running) return
        scope.launch {
            try {
                val body = JSONObject().put("text", m).put("lang", lang())
                if (conversation.isNotEmpty()) body.put("conversation", conversation)
                val turn = state.assistantCall("POST", "/v1/assistant/conversations", body)
                text = ""
                handles = turn.optInt("handles")
                val id = turn.optString("conversation")
                if (id != conversation) setConversation(id)
                running = true
                follow++
            } catch (e: Exception) {
                state.error = reasonText(context, e)
            }
        }
    }

    fun act(p: AsstProposal, verb: String) {
        scope.launch {
            try {
                val r = state.assistantCall("POST", "/v1/assistant/proposals/${p.id}/$verb", JSONObject())
                val updated = parseProposal(r.optJSONObject("proposal") ?: r)
                for ((k, e) in events.toMap()) if (e.proposal?.id == p.id) events[k] = e.copy(proposal = updated)
                if (verb == "apply") state.refresh()
            } catch (e: Exception) {
                state.error = reasonText(context, e)
            }
            follow++
        }
    }

    val current = info
    Column(Modifier.fillMaxSize()) {
        SubpageHeader(stringResource(R.string.ag_title), onBack) {
            if (current?.ready == true && !settings) {
                IconButton(onClick = { setConversation(""); handles = 0 }) {
                    Icon(painterResource(R.drawable.lc_sparkles), contentDescription = stringResource(R.string.asst_new_chat))
                }
                IconButton(onClick = { settings = true }) {
                    Icon(painterResource(R.drawable.lc_sliders_horizontal), contentDescription = stringResource(R.string.asst_settings))
                }
            }
        }
        when {
            current == null -> Text(
                loadError?.let { stringResource(R.string.page_load_failed, it) } ?: stringResource(R.string.page_loading),
                style = MaterialTheme.typography.bodyMedium,
                color = c.muted,
                modifier = Modifier.padding(PageGutter),
            )
            !current.ready || settings -> Setup(state, current, onDone = { settings = false; scope.launch { load() } }, onCancel = if (current.ready) ({ settings = false }) else null)
            else -> {
                val list = events.values.sortedBy { it.id }.filter { it.type != "usage" && it.type != "done" }
                val newestPending = list.lastOrNull { it.proposal?.status == "pending" }?.proposal?.id
                val listState = rememberLazyListState()
                LaunchedEffect(list.lastOrNull()?.seq) { if (list.isNotEmpty()) listState.animateScrollToItem(list.size - 1) }
                LazyColumn(
                    Modifier.weight(1f).fillMaxWidth(),
                    state = listState,
                    contentPadding = PaddingValues(PageGutter),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (list.isEmpty()) {
                        item { Empty(onAsk = ::send) }
                    }
                    items(list, key = { it.id }) { e -> EventRow(e, e.proposal?.id == newestPending, onApply = { act(it, "apply") }, onReject = { act(it, "reject") }) }
                    if (running) {
                        item {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = c.accent)
                                Text(stringResource(R.string.asst_thinking), style = MaterialTheme.typography.bodySmall, color = c.muted)
                            }
                        }
                    }
                }
                Composer(
                    text = text,
                    onText = { text = it },
                    running = running,
                    handles = handles,
                    model = current.models.firstOrNull { it.id == current.model }?.name ?: current.model,
                    onSend = { send(text) },
                    onStop = { scope.launch { runCatching { state.assistantCall("POST", "/v1/assistant/conversations/$conversation/cancel", JSONObject()) } } },
                )
            }
        }
    }
}

/** An error in the person's language when Linker gave a known reason. */
private fun reasonText(context: Context, e: Throwable): String {
    val code = (e as? ApiException)?.reasonCode.orEmpty()
    if (code.isNotEmpty()) named(context, "reason_" + code.replace('.', '_'))?.let { return it }
    return e.message.orEmpty()
}

@Composable
private fun Empty(onAsk: (String) -> Unit) {
    val c = linkerColors
    LinkerCard(Modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().padding(20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Icon(painterResource(R.drawable.lc_sparkles), contentDescription = null, tint = c.muted, modifier = Modifier.size(28.dp))
            Text(stringResource(R.string.asst_empty), style = MaterialTheme.typography.titleSmall)
            listOf(R.string.asst_ex1, R.string.asst_ex2, R.string.asst_ex3, R.string.asst_ex4).forEach { id ->
                val q = stringResource(id)
                GhostButton(q, { onAsk(q) })
            }
        }
    }
}

@Composable
private fun EventRow(e: AsstEvent, primary: Boolean, onApply: (AsstProposal) -> Unit, onReject: (AsstProposal) -> Unit) {
    val c = linkerColors
    val context = LocalContext.current
    when (e.type) {
        "user" -> Row(Modifier.fillMaxWidth()) {
            Spacer(Modifier.weight(1f))
            Text(
                e.text,
                style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.widthIn(max = 300.dp).background(c.panel, RoundedCornerShape(16.dp)).padding(horizontal = 12.dp, vertical = 8.dp),
            )
        }
        "text" -> Text(markdown(e.text, c.soft.copy(alpha = 0.25f)), style = MaterialTheme.typography.bodyMedium)
        "tool" -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Box(Modifier.size(5.dp).background(if (e.toolStatus == "error") c.bad else c.soft, CircleShape))
            Text(
                named(context, "asst_tool_" + e.tool) ?: stringResource(R.string.asst_tool_other, e.tool),
                style = MaterialTheme.typography.bodySmall,
                color = c.muted,
            )
        }
        "proposal" -> e.proposal?.let { ProposalCard(it, primary, onApply, onReject) }
        "note" -> Text(
            stringResource(
                when (e.code) {
                    "assistant.applied" -> R.string.asst_note_applied
                    "assistant.failed" -> R.string.asst_note_failed
                    else -> R.string.asst_note_rejected
                },
            ),
            style = MaterialTheme.typography.bodySmall,
            color = c.muted,
            modifier = Modifier.fillMaxWidth(),
        )
        "error" -> LinkerCard(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(named(context, "reason_" + e.code.replace('.', '_')) ?: e.message, style = MaterialTheme.typography.bodyMedium, color = c.bad)
                named(context, "reason_" + e.code.replace('.', '_') + "_hint")?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted) }
            }
        }
    }
}

@Composable
private fun ProposalCard(p: AsstProposal, primary: Boolean, onApply: (AsstProposal) -> Unit, onReject: (AsstProposal) -> Unit) {
    val c = linkerColors
    val context = LocalContext.current
    val title = proposalTitle(context, p)
    val edge = if (p.status == "pending") (if (p.destructive) c.bad else c.accent) else c.line
    LinkerCard(Modifier.fillMaxWidth()) {
        Row {
            Box(Modifier.width(3.dp).fillMaxHeight().background(edge))
            Column(Modifier.padding(14.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(title, style = MaterialTheme.typography.titleSmall)
                p.changes.take(8).forEach { ch ->
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            named(context, "asst_act_" + ch.action) ?: ch.action,
                            style = MaterialTheme.typography.bodySmall,
                            color = when (ch.action) { "remove" -> c.bad; "add" -> c.good; else -> c.muted },
                            modifier = Modifier.width(56.dp),
                        )
                        Text(ch.name, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace), maxLines = 2)
                    }
                }
                p.warnings.forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = c.warn) }
                if (!p.dryRun) Text(stringResource(R.string.asst_card_no_preview), style = MaterialTheme.typography.bodySmall, color = c.muted)
                if (p.destructive && p.untrusted && p.status == "pending") {
                    Text(stringResource(R.string.asst_card_untrusted), style = MaterialTheme.typography.bodySmall, color = c.warn)
                }
                if (p.status == "failed" && p.error.isNotEmpty()) Text(p.error, style = MaterialTheme.typography.bodySmall, color = c.bad)
                when (p.status) {
                    "pending" -> Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                        GhostButton(stringResource(R.string.asst_card_not_now), { onReject(p) })
                        if (primary && !p.destructive) {
                            PrimaryButton(stringResource(R.string.asst_card_apply), { onApply(p) })
                        } else {
                            GhostButton(
                                stringResource(if (p.destructive) R.string.asst_card_apply_destructive else R.string.asst_card_apply),
                                { onApply(p) },
                                tone = if (p.destructive) c.bad else c.fg,
                            )
                        }
                    }
                    "applied" -> Text(stringResource(R.string.asst_card_applied), style = MaterialTheme.typography.bodySmall, color = c.good)
                    "rejected" -> Text(stringResource(R.string.asst_card_rejected), style = MaterialTheme.typography.bodySmall, color = c.muted)
                    "expired" -> Text(stringResource(R.string.asst_card_expired), style = MaterialTheme.typography.bodySmall, color = c.muted)
                    "failed" -> Text(stringResource(R.string.asst_card_failed), style = MaterialTheme.typography.bodySmall, color = c.bad)
                    else -> CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = c.accent)
                }
            }
        }
    }
}

@Composable
private fun Composer(text: String, onText: (String) -> Unit, running: Boolean, handles: Int, model: String, onSend: () -> Unit, onStop: () -> Unit) {
    val c = linkerColors
    Column(Modifier.fillMaxWidth().background(c.bg).imePadding().padding(horizontal = PageGutter, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (handles > 0) {
            Text(pluralStringResource(R.plurals.asst_handles, handles, handles), style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(
                value = text,
                onValueChange = onText,
                placeholder = { Text(stringResource(R.string.asst_placeholder)) },
                maxLines = 5,
                modifier = Modifier.weight(1f),
            )
            if (running) {
                GhostButton(stringResource(R.string.asst_stop), onStop)
            } else {
                PrimaryButton(stringResource(R.string.asst_send), onSend, enabled = text.isNotBlank(), icon = R.drawable.lc_arrow_up)
            }
        }
        Text(model, style = MaterialTheme.typography.labelSmall, color = c.muted)
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Setup(state: AppState, info: AsstInfo, onDone: () -> Unit, onCancel: (() -> Unit)?) {
    val c = linkerColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var provider by rememberSaveable { mutableStateOf(if (info.provider == "openai") "openai" else "anthropic") }
    val anthropic = info.models
    var model by rememberSaveable { mutableStateOf(info.model.ifEmpty { anthropic.firstOrNull { it.default }?.id.orEmpty() }) }
    var baseUrl by rememberSaveable { mutableStateOf(if (info.provider == "openai") info.baseUrl else "") }
    var key by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var menu by remember { mutableStateOf(false) }

    Column(Modifier.verticalScroll(rememberScrollState()).padding(PageGutter), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        LinkerCard(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(stringResource(R.string.asst_setup_title), style = MaterialTheme.typography.titleMedium)
                Text(stringResource(R.string.asst_setup_body), style = MaterialTheme.typography.bodySmall, color = c.muted)
                Segmented(
                    options = listOf("anthropic" to stringResource(R.string.asst_provider_anthropic), "openai" to stringResource(R.string.asst_provider_open_ai)),
                    selected = provider,
                    onSelect = { p ->
                        provider = p
                        model = if (p == info.provider) info.model else if (p == "anthropic") anthropic.firstOrNull { it.default }?.id.orEmpty() else ""
                    },
                )
                if (provider == "openai") {
                    OutlinedTextField(baseUrl, { baseUrl = it }, label = { Text(stringResource(R.string.asst_base_url)) }, singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri), modifier = Modifier.fillMaxWidth())
                    Text(stringResource(R.string.asst_base_url_hint), style = MaterialTheme.typography.bodySmall, color = c.muted)
                    OutlinedTextField(model, { model = it }, label = { Text(stringResource(R.string.asst_model)) }, singleLine = true, modifier = Modifier.fillMaxWidth())
                    Text(stringResource(R.string.asst_model_hint), style = MaterialTheme.typography.bodySmall, color = c.muted)
                } else {
                    ExposedDropdownMenuBox(expanded = menu, onExpandedChange = { menu = it }) {
                        OutlinedTextField(
                            value = anthropic.firstOrNull { it.id == model }?.name ?: model,
                            onValueChange = {},
                            readOnly = true,
                            label = { Text(stringResource(R.string.asst_model)) },
                            trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(expanded = menu) },
                            modifier = Modifier.menuAnchor().fillMaxWidth(),
                        )
                        ExposedDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                            anthropic.forEach { m ->
                                DropdownMenuItem(
                                    text = { Text("${m.name} · $${price(m.input)} / $${price(m.output)} ${stringResource(R.string.asst_per_m_tok)}") },
                                    onClick = { model = m.id; menu = false },
                                )
                            }
                        }
                    }
                }
                OutlinedTextField(
                    key,
                    { key = it },
                    label = { Text(stringResource(R.string.asst_key)) },
                    placeholder = { Text(stringResource(if (info.keySet && info.provider == provider) R.string.asst_key_saved else R.string.asst_key_placeholder)) },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(stringResource(if (info.store == "keystore") R.string.asst_key_store_android else R.string.asst_key_store_phone), style = MaterialTheme.typography.bodySmall, color = c.muted)
                Text(stringResource(R.string.asst_privacy), style = MaterialTheme.typography.bodySmall, color = c.muted)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                    onCancel?.let { GhostButton(stringResource(R.string.asst_cancel), it) }
                    PrimaryButton(stringResource(R.string.asst_save), {
                        busy = true
                        scope.launch {
                            try {
                                val s = JSONObject().put("provider", provider).put("model", model).put("enabled", true)
                                if (provider == "openai") s.put("base_url", baseUrl.trim())
                                state.assistantCall("PATCH", "/v1/assistant", s)
                                if (key.isNotBlank()) state.assistantCall("POST", "/v1/assistant/key", JSONObject().put("provider", provider).put("key", key.trim()))
                                key = ""
                                onDone()
                            } catch (e: Exception) {
                                state.error = reasonText(context, e)
                            }
                            busy = false
                        }
                    }, enabled = model.isNotBlank(), busy = busy)
                }
            }
        }
        Spacer(Modifier.height(8.dp))
    }
}

private fun price(v: Double): String = if (v < 1) String.format(Locale.ROOT, "%.2f", v) else String.format(Locale.ROOT, "%.0f", v)
