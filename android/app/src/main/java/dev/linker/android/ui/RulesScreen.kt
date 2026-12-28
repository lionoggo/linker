package dev.linker.android.ui

import android.icu.text.MessageFormat
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.layout.size
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.AppState
import dev.linker.android.Module
import dev.linker.android.ModuleSkip
import dev.linker.android.R
import dev.linker.android.Rule
import dev.linker.android.RuleEntry
import dev.linker.android.RuleList
import dev.linker.android.RuleText
import dev.linker.android.rulesInPlace
import dev.linker.android.ruleSourceTag
import dev.linker.android.ruleText
import dev.linker.android.searchRules

// Settings → Rules and Settings → Modules, read only: they are edited in
// Linker on a computer (web/src/pages/Rules.tsx, components/Modules.tsx),
// as on iOS (ios/App/Views/RulesModulesView.swift).

/** A subpage's title row, with Back (the system's back does the same). */
@Composable
internal fun PageTitle(title: String, onBack: () -> Unit, actions: @Composable () -> Unit = {}) {
    SubpageHeader(title, onBack) { actions() }
}

@Composable
internal fun Hint(text: String) {
    Text(text, style = MaterialTheme.typography.bodySmall, color = linkerColors.muted, modifier = Modifier.padding(horizontal = PageGutter + 4.dp, vertical = 14.dp))
}

@Composable
internal fun Loading() {
    Column(Modifier.fillMaxWidth().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        CircularProgressIndicator(Modifier.size(28.dp), strokeWidth = 2.5.dp, color = linkerColors.accent)
    }
}

/** The rules in the order they are checked, with search. */
@Composable
fun RulesScreen(state: AppState, onBack: () -> Unit) {
    var rules by remember { mutableStateOf<RuleList?>(null) }
    var query by rememberSaveable { mutableStateOf("") }
    var searching by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(Unit) { rules = state.rules() ?: RuleList(emptyList(), emptyList()) }

    LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
        item {
            PageTitle(stringResource(R.string.rules_title), onBack) {
                SearchButton(stringResource(R.string.rules_search)) { searching = true }
            }
        }
        if (searching || query.isNotEmpty()) {
            item {
                SearchField(query, { query = it }, stringResource(R.string.rules_search), onClose = { query = ""; searching = false }, Modifier.padding(horizontal = PageGutter, vertical = 4.dp))
            }
        }
        val all = rules
        if (all == null) {
            item { Loading() }
            return@LazyColumn
        }
        // What overrides add, in place and without a number; what they
        // take out, dimmed where it was.
        val shown = searchRules(rulesInPlace(all), query)
        itemsIndexed(shown, key = { _, e -> if (e is RuleEntry.Own) "r${e.n}" else "o${(e as RuleEntry.Added).index}" }) { i, e ->
            val c = linkerColors
            Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == shown.lastIndex, c.panel, c.line)) {
                when (e) {
                    is RuleEntry.Own -> RuleRow(e.n, e.rule, e.rule.removedBy?.let { stringResource(R.string.ovr_mark_removed, it) }, removed = e.rule.removedBy != null)
                    is RuleEntry.Added -> RuleRow(null, e.rule, stringResource(R.string.ovr_mark_from, e.override), removed = false)
                }
                if (i != shown.lastIndex) RowDivider(46.dp)
            }
        }
        item { Hint(stringResource(R.string.read_only_here)) }
    }
}

/** One rule: its number (none for one an override adds), a caption about an override, dimmed when one takes it out. */
@Composable
private fun RuleRow(n: Int?, r: Rule, caption: String? = null, removed: Boolean = false) {
    val tones = LocalTones.current
    Row(
        Modifier.fillMaxWidth().alpha(if (removed) 0.5f else 1f).padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(n?.toString().orEmpty(), style = MaterialTheme.typography.labelSmall.merge(Numeric), color = linkerColors.soft, textAlign = TextAlign.End, modifier = Modifier.widthIn(min = 24.dp).padding(top = 3.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                val text = when (val t = ruleText(r)) {
                    RuleText.EverythingElse -> stringResource(R.string.rules_everything_else)
                    is RuleText.Text -> t.text
                }
                Text(
                    text,
                    style = MaterialTheme.typography.bodyMedium,
                    textDecoration = if (removed) TextDecoration.LineThrough else null,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                ruleSourceTag(r)?.let { Tag(sourceLabel(it), linkerColors.muted) }
            }
            caption?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = if (removed) linkerColors.muted else linkerColors.accent2)
            }
            r.error?.let {
                Text("${stringResource(R.string.rules_unreadable)}: $it", style = MaterialTheme.typography.bodySmall, color = tones.bad)
            }
        }
        Text(r.policy, style = MaterialTheme.typography.labelMedium, color = linkerColors.muted, maxLines = 1, modifier = Modifier.padding(top = 2.dp))
    }
}

/** Which page wrote a rule, in the desktop's words; a source without words as it is. */
@Composable
private fun sourceLabel(source: String): String = when (source) {
    "device" -> stringResource(R.string.rules_src_device)
    "app" -> stringResource(R.string.rules_src_app)
    "browser" -> stringResource(R.string.rules_src_browser)
    "site" -> stringResource(R.string.rules_src_site)
    "category" -> stringResource(R.string.rules_src_category)
    "list" -> stringResource(R.string.rules_src_list)
    else -> source
}

/** Every module, in the order they apply; a tap opens one. */
@Composable
fun ModulesScreen(state: AppState, onBack: () -> Unit) {
    var modules by remember { mutableStateOf<List<Module>?>(null) }
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    // Before the module's page takes the screen: Back keeps the place.
    val list = rememberLazyListState()
    LaunchedEffect(Unit) { modules = state.modules() ?: emptyList() }

    val shown = open?.let { name -> modules?.firstOrNull { it.name == name } }
    if (shown != null) {
        ModuleScreen(shown) { open = null }
        return
    }
    LazyColumn(state = list, contentPadding = PaddingValues(bottom = 24.dp)) {
        item { PageTitle(stringResource(R.string.mod_title), onBack) }
        val all = modules
        when {
            all == null -> item { Loading() }
            // The desktop's "add one from an address" happens on the computer.
            all.isEmpty() -> {
                item { EmptyState(R.drawable.lc_puzzle, stringResource(R.string.mod_none), modifier = Modifier.padding(horizontal = PageGutter, vertical = 8.dp)) }
                item { Hint(stringResource(R.string.read_only_here)) }
            }
            else -> {
                itemsIndexed(all, key = { _, m -> m.name }) { i, m ->
                    val c = linkerColors
                    Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == all.lastIndex, c.panel, c.line)) {
                        ModuleRow(m) { open = m.name }
                        if (i != all.lastIndex) RowDivider()
                    }
                }
                item { Hint(stringResource(R.string.mod_hint) + "\n" + stringResource(R.string.mod_never_run) + "\n" + stringResource(R.string.read_only_here)) }
            }
        }
    }
}

@Composable
private fun ModuleRow(m: Module, onClick: () -> Unit) {
    val tones = LocalTones.current
    Column(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(m.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            if (m.hasUpdate) Tag(stringResource(R.string.mod_update_available), tones.warn)
            Tag(
                stringResource(if (m.enabled) R.string.module_on else R.string.module_off),
                if (m.enabled) linkerColors.good else linkerColors.muted,
            )
        }
        m.description?.let {
            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Text(
            counts(m) + " · " + (if (m.remote) m.source else stringResource(R.string.mod_pasted)),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        m.lastError?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = tones.bad, maxLines = 2) }
    }
}

/** One module: where its unknown policies go, its rules, those not used now, and what it skipped. */
@Composable
private fun ModuleScreen(m: Module, onBack: () -> Unit) {
    val rulesTitle = stringResource(R.string.mod_show_rules, m.name)
    val leftOutTitle = pluralLeftOut(m.leftOut.size)
    val skippedTitle = stringResource(R.string.mod_skipped)
    LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
        item { PageTitle(m.name, onBack) }
        item {
            LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter, vertical = 8.dp)) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    SectionLabel(stringResource(R.string.mod_via))
                    Text(viaText(m.via), style = MaterialTheme.typography.bodyLarge)
                    Text(counts(m), style = MaterialTheme.typography.bodyMedium, color = linkerColors.muted)
                    m.description?.let { Text(it, style = MaterialTheme.typography.bodyMedium) }
                }
            }
        }
        lines(rulesTitle, m.rules, dim = false)
        if (m.leftOut.isNotEmpty()) lines(leftOutTitle, m.leftOut, dim = true)
        if (m.skipped.isNotEmpty()) {
            item { SectionTitle(skippedTitle) }
            items(m.skipped) { s ->
                Text(skipText(s), style = MaterialTheme.typography.bodySmall, color = linkerColors.muted, modifier = Modifier.padding(horizontal = PageGutter + 4.dp, vertical = 4.dp))
            }
        }
    }
}

// Section titles are computed in composition and passed in: LazyListScope
// is not a composable scope.
private fun androidx.compose.foundation.lazy.LazyListScope.lines(title: String, lines: List<String>, dim: Boolean) {
    item { SectionTitle(title) }
    items(lines) { line ->
        Text(
            line,
            style = MaterialTheme.typography.bodySmall,
            fontFamily = FontFamily.Monospace,
            color = if (dim) linkerColors.muted else linkerColors.fg,
            modifier = Modifier.padding(horizontal = PageGutter + 4.dp, vertical = 3.dp),
        )
    }
}

@Composable
private fun pluralLeftOut(n: Int): String = pluralStringResource(R.plurals.mod_left_out, n, n)

@Composable
private fun SectionTitle(text: String) {
    SectionLabel(text, Modifier.padding(start = PageGutter + 4.dp, end = PageGutter, top = 20.dp, bottom = 8.dp))
}

/** Where rules naming a policy Linker does not have go. */
@Composable
private fun viaText(via: String): String = when (via) {
    "proxy" -> stringResource(R.string.mod_via_proxy)
    "auto" -> stringResource(R.string.mod_via_auto)
    "direct" -> stringResource(R.string.mod_via_direct)
    else -> via.removePrefix("node:")
}

/** "12 rules · 3 hosts · 1 DNS server": one text with three plurals, an ICU message. */
@Composable
private fun counts(m: Module): String {
    val pattern = stringResource(R.string.mod_counts)
    val locale = LocalConfiguration.current.locales[0]
    return remember(pattern, locale, m.rules.size, m.hosts, m.dnsPolicy) {
        runCatching {
            MessageFormat(pattern, locale).format(mapOf("rules" to m.rules.size, "hosts" to m.hosts, "dns" to m.dnsPolicy))
        }.getOrDefault("${m.rules.size} · ${m.hosts} · ${m.dnsPolicy}")
    }
}

/** "[Script] line 12: scripts are never run", as the desktop's skipText. */
@Composable
private fun skipText(s: ModuleSkip): String {
    val where = when {
        s.line > 0 -> stringResource(R.string.mod_skip_line, s.section, s.line.toString())
        s.lines > 0 -> pluralStringResource(R.plurals.mod_skip_lines, s.lines, s.lines, s.section)
        else -> "[${s.section}]"
    }
    val key = s.key ?: ""
    val why = when (s.code) {
        "mitm" -> stringResource(R.string.mod_reason_mitm)
        "script" -> stringResource(R.string.mod_reason_script)
        "rewrite" -> stringResource(R.string.mod_reason_rewrite)
        "panel" -> stringResource(R.string.mod_reason_panel)
        "proxy" -> stringResource(R.string.mod_reason_proxy)
        "proxy_group" -> stringResource(R.string.mod_reason_proxy_group)
        "section" -> stringResource(R.string.mod_reason_section)
        "general_dns" -> stringResource(R.string.mod_reason_general_dns, key)
        "general" -> stringResource(R.string.mod_reason_general, key)
        "needs_mitm" -> stringResource(R.string.mod_reason_needs_mitm)
        "remote_list" -> stringResource(R.string.mod_reason_remote_list)
        "invalid_rule" -> stringResource(R.string.mod_reason_invalid_rule)
        "final" -> stringResource(R.string.mod_reason_final)
        "host_value" -> stringResource(R.string.mod_reason_host_value)
        "host_mapping" -> stringResource(R.string.mod_reason_host_mapping, key)
        "dns_server" -> stringResource(R.string.mod_reason_dns_server, key)
        else -> s.reason ?: s.code
    }
    return "$where: $why"
}
