package dev.linker.android.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.Delay
import dev.linker.android.DownReason
import dev.linker.android.Group
import dev.linker.android.GroupSwitch
import dev.linker.android.MemberScore
import dev.linker.android.R
import dev.linker.android.ScoreState
import dev.linker.android.Status
import dev.linker.android.SwitchWhy
import dev.linker.android.currentText
import dev.linker.android.downReason
import dev.linker.android.groupKind
import dev.linker.android.onBackup
import dev.linker.android.otherGroups
import dev.linker.android.ratePercent
import dev.linker.android.scoreState
import dev.linker.android.shownMembers
import dev.linker.android.skippedMembers
import dev.linker.android.switchWhy
import dev.linker.android.untested
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

// Policy groups, as the desktop's Policies page (web/src/pages/Policies.tsx)
// and the iOS app's (ios/App/Views/LinesView.swift): under the lines, every
// group but the main one; a group's page shows its kind, the member in use,
// why a fallback group is on a backup, a smart group's last switch and its
// member scores, and lets people pick the member of a select group.

/** The groups under the lines, each opening its page. */
fun LazyListScope.policyGroupItems(status: Status, onOpen: (String) -> Unit) {
    val groups = otherGroups(status)
    if (groups.isEmpty()) return
    item(key = "pol:header") {
        SectionLabel(stringResource(R.string.pol_title), Modifier.padding(start = PageGutter + 4.dp, end = PageGutter, top = 28.dp, bottom = 8.dp))
    }
    itemsIndexed(groups, key = { _, g -> "pol:" + g.name }) { i, g ->
        val c = linkerColors
        Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == groups.lastIndex, c.panel, c.line)) {
            Row(
                Modifier.fillMaxWidth().clickable { onOpen(g.name) }.padding(horizontal = 16.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                IconBadge(R.drawable.lc_layers, tint = c.muted, size = 34.dp)
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(g.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f, fill = false))
                        Tag(kindText(g), c.muted)
                    }
                    currentText(g)?.let {
                        Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted)
                    }
                }
                Icon(painterResource(R.drawable.lc_chevron_right), contentDescription = null, tint = c.soft, modifier = Modifier.size(18.dp))
            }
            if (i != groups.lastIndex) RowDivider(start = 64.dp)
        }
    }
}

/** One group's page. Back (the system's or the arrow) returns to the lines. */
@Composable
fun GroupScreen(
    name: String,
    status: Status?,
    delays: Map<String, Delay>,
    nodeKinds: Map<String, String>,
    testing: Boolean,
    busy: Boolean,
    onBack: () -> Unit,
    onSelect: (group: String, member: String) -> Unit,
    onTest: (group: String) -> Unit,
) {
    val c = linkerColors
    var query by rememberSaveable(name) { mutableStateOf("") }
    var byLatency by rememberSaveable(name) { mutableStateOf(false) }
    var searching by rememberSaveable(name) { mutableStateOf(false) }
    var detail by rememberSaveable(name) { mutableStateOf<String?>(null) }
    val g = status?.groups?.firstOrNull { it.name == name }

    LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
        item {
            SubpageHeader(name, onBack) {
                SearchButton(stringResource(R.string.pol_search_group, name)) { searching = true }
                FilterMenu(
                    listOf(
                        MenuSection(
                            stringResource(R.string.sort),
                            listOf(
                                MenuChoice(stringResource(R.string.lines_sort_default), !byLatency) { byLatency = false },
                                MenuChoice(stringResource(R.string.pol_sort), byLatency) { byLatency = true },
                            ),
                        ),
                    ),
                    filtered = false,
                )
            }
        }
        if (g == null) {
            item { EmptyState(R.drawable.lc_layers, stringResource(R.string.pol_empty), modifier = Modifier.padding(PageGutter)) }
            return@LazyColumn
        }
        if (searching || query.isNotEmpty()) {
            item {
                SearchField(
                    query, { query = it }, stringResource(R.string.pol_search_group, name),
                    onClose = { query = ""; searching = false },
                    modifier = Modifier.padding(horizontal = PageGutter, vertical = 8.dp),
                )
            }
        }
        item {
            Summary(g, testing, onTest = { onTest(name) })
        }
        val members = shownMembers(g, query, byLatency, delays)
        // A load balancer has no one choice: each connection picks.
        val current = if (g.type == "load-balance") null else g.selected
        itemsIndexed(members, key = { _, m -> "m:$m" }) { i, m ->
            val sc = g.scores?.get(m)
            val detailText = if (g.scores != null) scoreDetail(sc) else null
            MemberRow(
                group = g,
                member = m,
                current = m == current,
                kind = nodeKinds[m] ?: if (m == "DIRECT" || m == "REJECT") stringResource(R.string.pol_builtin) else stringResource(R.string.pol_group),
                delay = delays[m],
                enabled = !busy,
                first = i == 0,
                last = i == members.lastIndex,
                onClick = when {
                    // Only a select group is picked by hand.
                    g.type == "select" -> { -> if (m != g.selected) onSelect(g.name, m) }
                    // A smart member's score, in full sentences.
                    detailText != null -> { -> detail = "$m\n\n$detailText" }
                    else -> null
                },
            )
        }
        if (query.isNotBlank() && members.size != g.members.size) {
            item {
                Text(
                    pluralStringResource(R.plurals.pol_shown, g.members.size, g.members.size, members.size.toString()),
                    style = MaterialTheme.typography.bodySmall,
                    color = c.muted,
                    modifier = Modifier.padding(horizontal = PageGutter + 4.dp, vertical = 12.dp),
                )
            }
        }
    }

    detail?.let { text ->
        // A smart member's score in full sentences, in a sheet.
        LinkerSheet(onDismiss = { detail = null }, title = text.substringBefore("\n\n")) {
            Text(text.substringAfter("\n\n"), style = MaterialTheme.typography.bodyMedium)
        }
    }
}

/** Kind, members, the member in use, a fallback's backup and a smart group's last switch; Test. */
@Composable
private fun Summary(g: Group, testing: Boolean, onTest: () -> Unit) {
    val c = linkerColors
    LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter, vertical = 8.dp)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        pluralStringResource(R.plurals.pol_members, g.members.size, g.members.size) + " · " + kindText(g),
                        style = MaterialTheme.typography.bodyMedium,
                        color = c.muted,
                    )
                    currentText(g)?.let {
                        Text("${stringResource(R.string.lines_current)}: $it", style = MaterialTheme.typography.titleSmall)
                    }
                }
                GhostButton(stringResource(R.string.pol_test), onTest, enabled = g.members.isNotEmpty(), busy = testing, icon = R.drawable.lc_gauge)
            }
            if (onBackup(g)) {
                Text(stringResource(R.string.pol_on_backup), style = MaterialTheme.typography.labelLarge, color = c.warn)
                Text(stringResource(R.string.pol_backup_using, g.selected), style = MaterialTheme.typography.bodySmall, color = c.muted)
                for (m in skippedMembers(g)) {
                    Text(
                        stringResource(R.string.pol_backup_why, m, downText(downReason(g.unhealthy[m]))),
                        style = MaterialTheme.typography.bodySmall,
                        color = c.muted,
                    )
                }
            }
            g.lastSwitch?.let { sw ->
                Text(
                    (if (sw.from.isEmpty()) stringResource(R.string.pol_first_pick, shortTime(sw.at), sw.to)
                    else stringResource(R.string.pol_last_switch, shortTime(sw.at), sw.from, sw.to)) + " · " + switchText(sw),
                    style = MaterialTheme.typography.bodySmall,
                    color = c.muted,
                )
            }
        }
    }
}

@Composable
private fun MemberRow(group: Group, member: String, current: Boolean, kind: String, delay: Delay?, enabled: Boolean, first: Boolean, last: Boolean, onClick: (() -> Unit)?) {
    val c = linkerColors
    val sc = group.scores?.get(member)
    Column(Modifier.padding(horizontal = PageGutter).cardItem(first, last, if (current) c.tint(0.08f) else c.panel, c.line)) {
        Row(
            Modifier.fillMaxWidth()
                .semantics { selected = current }
                .let { if (onClick != null) it.clickable(enabled = enabled, onClick = onClick) else it }
                .drawBehind { if (current) drawRect(c.accent, size = Size(3.dp.toPx(), size.height)) }
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    // The whole name, as on the Lines page (V2EX #346).
                    Text(
                        member, style = MaterialTheme.typography.bodyLarge,
                        fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f, fill = false),
                    )
                    if (current) CurrentTag(stringResource(R.string.lines_current))
                    if (group.scores != null) ScoreBadge(sc)
                }
                Text(kind, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                DelayCause(delay)
                scoreLine(sc)?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall.merge(Numeric), color = c.muted, maxLines = 1)
                }
            }
            DelayText(delay)
        }
        if (!last) RowDivider()
    }
}

/** "score 87" (red when down, grey when untested or just started), or "not tested". */
@Composable
private fun ScoreBadge(sc: MemberScore?) {
    val tones = LocalTones.current
    val text = if (untested(sc)) stringResource(R.string.pol_score_untested) else stringResource(R.string.pol_score, sc!!.score.toString())
    val tone = when {
        sc?.down == true -> tones.bad
        untested(sc) || sc?.few == true -> linkerColors.muted
        else -> linkerColors.accentInk
    }
    Tag(text, tone)
}

/** "manual", "auto", "load balance · round-robin", ... */
@Composable
private fun kindText(g: Group): String {
    val kind = stringResource(
        when (groupKind(g.type)) {
            "url-test" -> R.string.group_url_test
            "fallback" -> R.string.group_fallback
            "load-balance" -> R.string.group_load_balance
            "smart" -> R.string.group_smart
            else -> R.string.group_select
        },
    )
    if (g.type != "load-balance") return kind
    val strategy = stringResource(if (g.strategy == "consistent-hashing") R.string.group_consistent_hashing else R.string.group_round_robin)
    return "$kind · $strategy"
}

@Composable
private fun downText(r: DownReason): String = when (r) {
    is DownReason.Check -> stringResource(R.string.pol_down_check, r.err)
    is DownReason.Failures -> pluralStringResource(R.plurals.pol_down_failures, r.n, r.n, r.err)
    DownReason.Unknown -> stringResource(R.string.pol_backup_unknown)
    is DownReason.Other -> r.text
}

@Composable
private fun switchText(sw: GroupSwitch): String = when (val w = switchWhy(sw)) {
    SwitchWhy.SpeedTest -> stringResource(R.string.pol_switch_speed_test, sw.to)
    SwitchWhy.FirstConnect -> stringResource(R.string.pol_first_connect)
    SwitchWhy.FirstHealth -> stringResource(R.string.pol_first_health)
    SwitchWhy.Tested -> stringResource(R.string.pol_switch_tested, sw.from, sw.to)
    SwitchWhy.Better -> stringResource(R.string.pol_switch_better, sw.to, sw.from)
    is SwitchWhy.DownFailures -> pluralStringResource(R.plurals.pol_switch_down_failures, w.n, w.n, sw.from)
    SwitchWhy.DownCheck -> stringResource(R.string.pol_switch_down_check, sw.from)
    SwitchWhy.Down -> stringResource(R.string.pol_switch_down, sw.from)
}

/** A smart member in one line: why it is down, "just started" or the rate; then the average time. */
@Composable
private fun scoreLine(sc: MemberScore?): String? {
    if (sc == null || sc.samples == 0) return null
    val first = when (val s = scoreState(sc)) {
        is ScoreState.DownFailures -> pluralStringResource(R.plurals.pol_score_down_failures, s.n, s.n)
        ScoreState.DownCheck -> stringResource(R.string.pol_score_down_check)
        ScoreState.Down -> stringResource(R.string.pol_score_down)
        ScoreState.Few -> stringResource(R.string.pol_score_few)
        is ScoreState.Rate -> "${s.percent}%"
    }
    return listOfNotNull(first, sc.latencyMs?.let { stringResource(R.string.latency_ms, it.toString()) }).joinToString(" · ")
}

/** The desktop's full sentences (its hover text): why it is down first, then score, rate and time. */
@Composable
private fun scoreDetail(sc: MemberScore?): String {
    if (sc == null || sc.samples == 0) return stringResource(R.string.pol_score_detail_none)
    val lines = mutableListOf<String>()
    if (sc.down && sc.downReason == "failures") lines += pluralStringResource(R.plurals.pol_detail_down_failures, sc.failures, sc.failures)
    else if (sc.down && sc.downReason == "check") lines += stringResource(R.string.pol_detail_down_check)
    lines += stringResource(R.string.pol_detail_score, sc.score.toString())
    lines += if (sc.few) stringResource(R.string.pol_detail_few) else stringResource(R.string.pol_detail_rate, ratePercent(sc).toString())
    lines += sc.latencyMs?.let { stringResource(R.string.pol_detail_ms, it.toString()) } ?: stringResource(R.string.pol_detail_no_ms)
    return lines.joinToString(" ")
}

private fun shortTime(iso: String): String =
    runCatching {
        OffsetDateTime.parse(iso).atZoneSameInstant(ZoneId.systemDefault())
            .format(DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT))
    }.getOrDefault(iso)
