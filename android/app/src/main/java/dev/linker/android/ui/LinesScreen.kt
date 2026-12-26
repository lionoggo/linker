package dev.linker.android.ui

import android.content.Context
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.ALL
import dev.linker.android.Delay
import dev.linker.android.Exit
import dev.linker.android.LineGrouping
import dev.linker.android.LineInfo
import dev.linker.android.MANUAL_SOURCE
import dev.linker.android.R
import dev.linker.android.Status
import dev.linker.android.UNKNOWN_REGION
import dev.linker.android.activeFilter
import dev.linker.android.arrangeLines
import dev.linker.android.atTop
import dev.linker.android.countryName
import dev.linker.android.linkerLang
import dev.linker.android.placeOf
import dev.linker.android.regionChips
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first

/** One line in the list, with what the filters and sections need. */
data class LineRow(
    val name: String,
    val title: String,
    val place: String,
    val flag: String,
    val region: String, // country code, or "?" when unknown
    val regionLabel: String,
    val source: String, // "manual" or "sub:<name>"
    val sourceLabel: String,
    val text: String, // lowercased, for search
) {
    val info get() = LineInfo(name, region, source, text)
}

private const val MANUAL = MANUAL_SOURCE
private const val UNKNOWN = UNKNOWN_REGION

/** The main group's lines (not Auto, built-ins or groups), with their place and source. */
fun lineRows(status: Status, regions: Map<String, Exit>, sources: Map<String, String>, lang: String, manualLabel: String): List<LineRow> {
    val group = status.mainGroup ?: return emptyList()
    val groupNames = status.groups.map { it.name }.toSet()
    return group.members
        .filter { it != status.autoMember && it != "DIRECT" && it != "REJECT" && it !in groupNames }
        .map { m ->
            val exit = regions[m]
            val p = placeOf(m, lang, exit?.country, exit?.city)
            val src = sources[m] ?: "profile"
            val sub = src.removePrefix("subscription:").takeIf { src.startsWith("subscription:") }
            val nick = status.nicknames[m]
            LineRow(
                name = m,
                title = nick ?: p.label,
                place = p.place,
                flag = p.flag,
                region = p.code.ifEmpty { UNKNOWN },
                regionLabel = if (p.code.isNotEmpty()) countryName(p.code, lang) else p.place,
                source = if (sub != null) "sub:$sub" else MANUAL,
                sourceLabel = sub ?: manualLabel,
                text = "$m ${nick ?: ""} ${p.place} ${p.label}".lowercase(),
            )
        }
}

/**
 * A choice the Lines page remembers on this device, under the desktop's
 * localStorage keys (linker.loc.*).
 */
@Composable
private fun rememberLinesPref(key: String, default: String): MutableState<String> {
    val prefs = LocalContext.current.getSharedPreferences("linker", Context.MODE_PRIVATE)
    val state = remember { mutableStateOf(prefs.getString("linker.loc.$key", default) ?: default) }
    LaunchedEffect(state.value) { prefs.edit().putString("linker.loc.$key", state.value).apply() }
    return state
}

/** What the list holds, in order, so the line in use can be found and scrolled to. */
private sealed interface Entry {
    val key: String

    data class Title(val text: String) : Entry {
        override val key get() = "t:$text"
    }

    /** A row of a section's card: the first has its top corners, the last its bottom ones. */
    data class Line(val row: LineRow, val first: Boolean, val last: Boolean) : Entry {
        override val key get() = "l:${row.name}"
    }

    /** Two lines side by side in the cards view. */
    data class Cards(val a: LineRow, val b: LineRow?) : Entry {
        override val key get() = "c:${a.name}"
    }
}

/**
 * The main group's lines, as the desktop's Lines page (web/src/pages/
 * Locations.tsx, v0.3.9) and iOS (#92): one row of region chips, search
 * behind an icon, a Filters menu (source, grouping, sort, view), list or
 * cards. The line in use is marked in the list; the locate button scrolls
 * to it, and so does opening the page. Test speed tests the lines shown.
 * Every other policy group follows, under Policy groups.
 */
@Composable
fun LinesScreen(
    status: Status?,
    delays: Map<String, Delay>,
    regions: Map<String, Exit>,
    sources: Map<String, String>,
    testing: Boolean,
    busy: Boolean,
    onSelect: (group: String, member: String) -> Unit,
    onTest: (List<String>) -> Unit,
    onAddAuto: () -> Unit = {},
    onOpenGroup: (String) -> Unit = {},
    // Kept by the caller, so Back from a policy group's page returns to the
    // same place in the list (V2EX #214).
    list: LazyListState = rememberLazyListState(),
) {
    val c = linkerColors
    val lang = remember { linkerLang() }
    val manual = stringResource(R.string.lines_manual)
    val haptic = rememberHaptic()
    var query by rememberSaveable { mutableStateOf("") }
    var searching by rememberSaveable { mutableStateOf(false) }
    var region by rememberLinesPref("region", ALL)
    var source by rememberLinesPref("source", ALL)
    var grouping by rememberLinesPref("group", LineGrouping.Place.key)
    var sort by rememberLinesPref("sort", "default")
    var view by rememberLinesPref("view", "list")
    var moreRegions by rememberSaveable { mutableStateOf(false) }
    var flash by remember { mutableStateOf<String?>(null) }
    var locate by remember { mutableStateOf(false) }
    var opened by rememberSaveable { mutableStateOf(false) }

    val group = status?.mainGroup
    val all = if (status != null) lineRows(status, regions, sources, lang, manual) else emptyList()
    val byInfo = all.associateBy { it.name }
    val bySpeed = sort == "speed"
    val sections = arrangeLines(all, { it.info }, query, region, source, LineGrouping.of(grouping), bySpeed, delays)
    val shown = sections.flatMap { it.lines }
    val regionOn = activeFilter(region, all.map { it.region })
    val sourceOn = activeFilter(source, all.map { it.source })
    val regionCounts = all.groupingBy { it.region }.eachCount()
    val (chips, hidden) = regionChips(regionCounts, regionOn)
    val sourceOptions = all.groupBy { it.source }.entries.map { Triple(it.key, it.value.first().sourceLabel, it.value.size) }

    // What traffic uses now, and how it got there.
    val exit = status?.exitNode?.takeIf { it != "DIRECT" && it != "REJECT" }
    val auto = status?.autoMember
    val offerAuto = status?.canAddAuto == true
    val direct = group?.selected == "DIRECT"
    val tagFor = @Composable { name: String ->
        when {
            name != exit -> null
            group?.selected == name -> stringResource(R.string.lines_current)
            group?.selected == auto -> stringResource(R.string.lines_auto_using)
            else -> stringResource(R.string.lines_exit_now)
        }
    }

    // The list's rows after the fixed ones at the top.
    val entries = buildList {
        val titled = LineGrouping.of(grouping) != LineGrouping.None && sections.size > 1
        for (s in sections) {
            if (titled) {
                val first = byInfo.getValue(s.lines.first().name)
                add(Entry.Title(if (LineGrouping.of(grouping) == LineGrouping.Place) "${first.flag} ${first.regionLabel} · ${s.lines.size}" else "${first.sourceLabel} · ${s.lines.size}"))
            }
            if (view == "cards") {
                s.lines.chunked(2).forEach { add(Entry.Cards(it[0], it.getOrNull(1))) }
            } else {
                s.lines.forEachIndexed { i, r -> add(Entry.Line(r, i == 0, i == s.lines.lastIndex)) }
            }
        }
    }
    val fixed = 1 + (if (direct) 1 else 0) + (if (auto != null || offerAuto) 1 else 0) + (if (shown.isEmpty() && all.isNotEmpty()) 1 else 0)
    fun indexOfExit(): Int = entries.indexOfFirst {
        (it is Entry.Line && it.row.name == exit) || (it is Entry.Cards && (it.a.name == exit || it.b?.name == exit))
    }

    // Brings a row into view, a third of the way down, unless it is
    // already wholly on screen (so the page does not jump for nothing).
    suspend fun reveal(index: Int, animate: Boolean) {
        snapshotFlow { list.layoutInfo.totalItemsCount }.first { it > index }
        val info = list.layoutInfo
        val item = info.visibleItemsInfo.firstOrNull { it.index == index }
        if (item != null && item.offset >= info.viewportStartOffset && item.offset + item.size <= info.viewportEndOffset) return
        val offset = -(info.viewportEndOffset - info.viewportStartOffset) / 3
        if (animate) list.animateScrollToItem(index, offset) else list.scrollToItem(index, offset)
    }

    // The locate button: scroll to the line in use and light it up, once
    // the list holds it (after clearing the filters that hid it).
    LaunchedEffect(locate, entries.size) {
        if (!locate) return@LaunchedEffect
        val i = indexOfExit()
        if (i >= 0) {
            locate = false
            reveal(fixed + i, animate = true)
            flash = exit
            delay(1500)
            flash = null
        }
    }
    // Opening the page shows the line in use, if the filters show it; not
    // when coming back to a list already scrolled (Back from a group).
    LaunchedEffect(exit != null && entries.isNotEmpty()) {
        if (!opened && exit != null && entries.isNotEmpty()) {
            opened = true
            if (!atTop(list.firstVisibleItemIndex, list.firstVisibleItemScrollOffset)) return@LaunchedEffect
            val i = indexOfExit()
            if (i >= 0) reveal(fixed + i, animate = false)
        }
    }

    // Pull down to test the lines shown, as the gauge does.
    Refreshable(testing, { if (shown.isNotEmpty()) onTest(shown.map { it.name }) }) {
        LazyColumn(state = list, contentPadding = PaddingValues(bottom = 24.dp)) {
            item(key = "top") {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    PageHeader(stringResource(R.string.nav_lines), subtitle = stringResource(R.string.lines_subtitle)) {
                        // Test speed: the lines shown (a count on it when filtered).
                        val testLabel = if (shown.size < all.size) pluralStringResource(R.plurals.loc_test_n, shown.size, shown.size) else stringResource(R.string.lines_test)
                        IconAction(testLabel, R.drawable.lc_gauge, enabled = !testing && shown.isNotEmpty(), onClick = { onTest(shown.map { it.name }) }) {
                            if (testing) {
                                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = c.accent)
                            } else {
                                BadgedBox(badge = { if (shown.size < all.size) Badge(containerColor = c.accent, contentColor = c.onAccent) { Text(shown.size.toString()) } }) {
                                    Icon(painterResource(R.drawable.lc_gauge), contentDescription = null, modifier = Modifier.size(22.dp))
                                }
                            }
                        }
                        if (exit != null) {
                            IconAction(stringResource(R.string.loc_locate_current, status.label(exit)), R.drawable.lc_locate_fixed, onClick = {
                                // Clear what hides it, then scroll to it.
                                if (shown.none { it.name == exit }) {
                                    query = ""; searching = false; region = ALL; source = ALL
                                }
                                locate = true
                            })
                        }
                        SearchButton(stringResource(R.string.lines_search)) { searching = true }
                        FilterMenu(
                            listOfNotNull(
                                if (sourceOptions.size > 1) {
                                    MenuSection(
                                        stringResource(R.string.loc_filter_source),
                                        listOf(MenuChoice(stringResource(R.string.all), sourceOn == ALL) { source = ALL }) +
                                            sourceOptions.map { (key, label, n) -> MenuChoice("$label $n", sourceOn == key) { source = key } },
                                    )
                                } else {
                                    null
                                },
                                MenuSection(
                                    stringResource(R.string.loc_group),
                                    listOf(
                                        LineGrouping.Place to R.string.loc_by_place,
                                        LineGrouping.Subscription to R.string.loc_by_sub,
                                        LineGrouping.None to R.string.loc_no_group,
                                    ).map { (g, label) -> MenuChoice(stringResource(label), LineGrouping.of(grouping) == g) { grouping = g.key } },
                                ),
                                MenuSection(
                                    stringResource(R.string.sort),
                                    listOf(
                                        MenuChoice(stringResource(R.string.lines_sort_default), !bySpeed) { sort = "default" },
                                        MenuChoice(stringResource(R.string.lines_sort_speed), bySpeed) { sort = "speed" },
                                    ),
                                ),
                                MenuSection(
                                    stringResource(R.string.loc_view),
                                    listOf(
                                        MenuChoice(stringResource(R.string.loc_view_list), view != "cards") { view = "list" },
                                        MenuChoice(stringResource(R.string.loc_view_cards), view == "cards") { view = "cards" },
                                    ),
                                ),
                            ),
                            filtered = sourceOn != ALL,
                        )
                    }
                    if (searching || query.isNotEmpty()) {
                        SearchField(
                            query, { query = it }, stringResource(R.string.lines_search),
                            onClose = { query = ""; searching = false },
                            modifier = Modifier.padding(horizontal = PageGutter),
                        )
                    }
                    // The whole row for regions; it scrolls, "N more" last.
                    if (regionCounts.size > 1) {
                        val names = all.associate { it.region to it.regionLabel }
                        val flags = all.associate { it.region to it.flag }
                        val showing = if (moreRegions) regionCounts.keys.sortedByDescending { regionCounts[it] } else chips
                        LazyRow(
                            Modifier.fillMaxWidth(),
                            contentPadding = PaddingValues(horizontal = PageGutter),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            item { FilterPill(stringResource(R.string.all), regionOn == ALL, { region = ALL }) }
                            items(showing, key = { it }) { r ->
                                val flag = flags[r]?.takeIf { it.isNotEmpty() }?.let { "$it " }.orEmpty()
                                FilterPill("$flag${names[r] ?: r}", regionOn == r, { region = r }, count = regionCounts[r])
                            }
                            if (hidden > 0 || moreRegions) {
                                item {
                                    LinkButton(
                                        if (moreRegions) stringResource(R.string.loc_fewer) else stringResource(R.string.loc_more_regions, hidden.toString()),
                                        { moreRegions = !moreRegions },
                                    )
                                }
                            }
                        }
                    }
                    Spacer(Modifier.size(4.dp))
                }
            }
            if (direct) {
                item(key = "direct") {
                    // The desktop's notice: a card with the accent edge.
                    LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter, vertical = 4.dp)) {
                        Column(
                            Modifier.drawBehind { drawRect(c.accent, size = Size(3.dp.toPx(), size.height)) }.padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(stringResource(R.string.loc_direct_now), style = MaterialTheme.typography.titleSmall)
                            Text(stringResource(R.string.loc_direct_now_hint), style = MaterialTheme.typography.bodySmall, color = c.muted)
                        }
                    }
                }
            }
            if (group != null && auto != null) {
                item(key = "auto") {
                    AutoItem(
                        // The Auto group's own pick, whether or not it is in use.
                        subtitle = status.groups.firstOrNull { it.name == auto }?.let { it.now ?: it.selected.ifEmpty { null } }
                            ?.let { "${stringResource(R.string.lines_auto_using)} ${status.label(it)}" }
                            ?: stringResource(R.string.lines_auto_body),
                        on = group.selected == auto,
                        enabled = !busy,
                        onClick = { haptic(); onSelect(group.name, auto) },
                    ) { on ->
                        DelayText(delays[auto])
                        if (on) ChosenCheck()
                    }
                }
            } else if (offerAuto) {
                item(key = "auto") {
                    val label = stringResource(R.string.lines_auto_add_label)
                    AutoItem(stringResource(R.string.lines_auto_body)) {
                        GhostButton(stringResource(R.string.lines_auto_add), onAddAuto, Modifier.semantics { contentDescription = label }, enabled = !busy)
                    }
                }
            }
            if (status?.lostMainGroup == true) {
                item(key = "lost") {
                    // The main group was made automatic, so there is no line to
                    // choose; the lines are still there, and this brings them back.
                    EmptyState(
                        R.drawable.lc_sparkles,
                        stringResource(R.string.lines_lost_title),
                        modifier = Modifier.padding(horizontal = PageGutter, vertical = 8.dp),
                        body = stringResource(R.string.lines_lost_body),
                    ) {
                        PrimaryButton(stringResource(R.string.lines_lost_action), onAddAuto, enabled = !busy)
                    }
                }
            }
            if (shown.isEmpty() && all.isNotEmpty()) {
                item(key = "none") {
                    EmptyState(
                        R.drawable.lc_search,
                        stringResource(R.string.lines_no_match),
                        modifier = Modifier.padding(horizontal = PageGutter, vertical = 8.dp),
                    ) {
                        GhostButton(stringResource(R.string.lines_clear), { query = ""; searching = false; region = ALL; source = ALL })
                    }
                }
            }
            items(entries, key = { it.key }) { e ->
                when (e) {
                    is Entry.Title -> Text(
                        e.text,
                        style = MaterialTheme.typography.labelLarge,
                        color = c.muted,
                        modifier = Modifier.padding(start = PageGutter + 4.dp, top = 18.dp, bottom = 8.dp),
                    )
                    is Entry.Line -> LineItem(
                        row = e.row,
                        subtitle = if (sourceOptions.size > 1) "${e.row.place} · ${e.row.sourceLabel}" else e.row.place,
                        delay = delays[e.row.name],
                        tag = tagFor(e.row.name),
                        highlight = flash == e.row.name,
                        enabled = !busy && group != null,
                        first = e.first,
                        last = e.last,
                        onClick = { group?.let { haptic(); onSelect(it.name, e.row.name) } },
                    )
                    // Names grow; the two cards of a row stay the same height.
                    is Entry.Cards -> Row(Modifier.padding(horizontal = PageGutter, vertical = 4.dp).height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for (r in listOfNotNull(e.a, e.b)) {
                            LineCard(
                                r, delays[r.name], tagFor(r.name), highlight = flash == r.name, enabled = !busy && group != null,
                                modifier = Modifier.weight(1f).fillMaxHeight(),
                            ) { group?.let { haptic(); onSelect(it.name, r.name) } }
                        }
                        if (e.b == null) Spacer(Modifier.weight(1f))
                    }
                }
            }
            // Advanced: every other policy group, as the desktop's Policies page.
            if (status != null) policyGroupItems(status, onOpenGroup)
        }
    }
}

/**
 * "Automatic (fastest)" above the lines, as a row like theirs: chosen, it
 * has the same tint and bar. Without onClick only its trailing button acts
 * (the offer to add an automatic group).
 */
@Composable
private fun AutoItem(
    subtitle: String,
    on: Boolean = false,
    enabled: Boolean = true,
    onClick: (() -> Unit)? = null,
    trailing: @Composable (Boolean) -> Unit,
) {
    val c = linkerColors
    Column(Modifier.padding(horizontal = PageGutter, vertical = 4.dp).cardItem(first = true, last = true, if (on) c.tint(0.08f) else c.panel, c.line)) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 64.dp)
                .then(if (onClick != null) Modifier.semantics { selected = on }.clickable(enabled = enabled, onClick = onClick) else Modifier)
                .drawBehind { if (on) drawRect(c.accent, size = Size(3.dp.toPx(), size.height)) }
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            IconBadge(R.drawable.lc_sparkles, size = 28.dp)
            Column(Modifier.weight(1f)) {
                Text(
                    stringResource(R.string.home_auto),
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = androidx.compose.ui.text.font.FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
            trailing(on)
        }
    }
}

/** A line in a section's card: flag, name and the current tag, place; bars and latency. */
@Composable
private fun LineItem(
    row: LineRow,
    subtitle: String,
    delay: Delay?,
    tag: String?,
    highlight: Boolean,
    enabled: Boolean,
    first: Boolean,
    last: Boolean,
    onClick: () -> Unit,
) {
    val c = linkerColors
    val current = tag != null
    val fill = when {
        highlight -> c.tint(0.2f)
        current -> c.tint(0.08f)
        else -> c.panel
    }
    Column(Modifier.padding(horizontal = PageGutter).cardItem(first, last, fill, c.line)) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 64.dp)
                .semantics { selected = current }
                .clickable(enabled = enabled, onClick = onClick)
                // The desktop's current bar: the accent on the row's start edge.
                .drawBehind { if (current) drawRect(c.accent, size = Size(3.dp.toPx(), size.height)) }
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Flag(row.flag.ifEmpty { "🌐" }, 24.sp)
            Column(Modifier.weight(1f)) {
                // The whole name, on as many lines as it needs, and the whole
                // width: providers' names often share a long prefix ("🇯🇵 Japan
                // Premium IEPL 01 x2.0"), and any limit can cut them all to
                // the same text (V2EX #296, #346). The current tag sits on the
                // place's row, where it leaves the name its room.
                Text(
                    row.title,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = androidx.compose.ui.text.font.FontWeight.Medium,
                )
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(subtitle, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                    if (tag != null) CurrentTag(tag)
                }
                DelayCause(delay)
            }
            SignalBars(delay)
            DelayText(delay, colored = false)
        }
        if (!last) RowDivider(start = 54.dp)
    }
}

/** A line in the cards view: flag and latency, name, place, the current tag. */
@Composable
private fun LineCard(r: LineRow, delay: Delay?, tag: String?, highlight: Boolean, enabled: Boolean, modifier: Modifier, onClick: () -> Unit) {
    val c = linkerColors
    LinkerCard(
        modifier.semantics { selected = tag != null },
        selected = tag != null,
        color = when {
            highlight -> c.tint(0.2f)
            tag != null -> c.tint(0.08f)
            else -> c.panel
        },
        onClick = onClick,
        enabled = enabled,
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Flag(r.flag.ifEmpty { "🌐" }, 20.sp, Modifier.weight(1f))
                DelayText(delay)
            }
            Text(r.title, style = MaterialTheme.typography.bodyMedium, fontWeight = androidx.compose.ui.text.font.FontWeight.Medium)
            Text(r.place, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            DelayCause(delay)
            if (tag != null) CurrentTag(tag)
        }
    }
}
