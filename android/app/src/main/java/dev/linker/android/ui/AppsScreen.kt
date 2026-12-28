package dev.linker.android.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.AppLabels
import dev.linker.android.AppRow
import dev.linker.android.AppState
import dev.linker.android.R
import dev.linker.android.RouteKind
import dev.linker.android.SeenApp
import dev.linker.android.appRows
import dev.linker.android.countryName
import dev.linker.android.flagOf
import dev.linker.android.linkerLang
import dev.linker.android.placeOf
import dev.linker.android.routeKind
import dev.linker.android.searchApps
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** A country the lines exit in, for the route menu: its code, flag, name and how many lines. */
private data class Country(val code: String, val flag: String, val name: String, val lines: Int)

/** A line for the route menu. */
private data class LineChoice(val node: String, val flag: String, val label: String, val place: String)

/**
 * Apps: how each app's traffic goes, as the desktop's Apps page
 * (web/src/pages/Apps.tsx): the Home choice, the fastest line, a country
 * or one line, or direct. Lists the apps with a launcher entry and the
 * apps seen online (the daemon names them by package); a choice becomes a
 * package rule (POST /v1/apps/route).
 */
@Composable
fun AppsScreen(state: AppState, labels: AppLabels) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val c = linkerColors
    val lang = remember { linkerLang() }
    var seen by remember { mutableStateOf<List<SeenApp>>(emptyList()) }
    var installed by remember { mutableStateOf<List<Pair<String, String>>?>(null) }
    var query by rememberSaveable { mutableStateOf("") }
    var searching by rememberSaveable { mutableStateOf(false) }
    var open by remember { mutableStateOf<AppRow?>(null) }
    var refreshing by remember { mutableStateOf(false) }
    val status = state.status

    LaunchedEffect(Unit) { installed = withContext(Dispatchers.IO) { labels.launchable(context.packageName) } }
    LaunchedEffect(Unit) {
        while (true) {
            seen = state.apps()
            delay(5000)
        }
    }

    val rows = remember(seen, installed) { appRows(seen, installed.orEmpty(), { labels.label(it) }, context.packageName) }
    val shown = searchApps(rows, query)

    // What the route menu offers: the countries the lines exit in, then the lines.
    val lines = status?.let { s -> lineRows(s, state.regions, state.sources, lang, stringResource(R.string.lines_manual)) }.orEmpty()
    val countries = lines.filter { it.region != dev.linker.android.UNKNOWN_REGION }
        .groupBy { it.region }
        .map { (code, ls) -> Country(code, ls.first().flag, countryName(code, lang), ls.size) }
        .sortedByDescending { it.lines }
    val lineChoices = lines.map { LineChoice(it.name, it.flag, it.title, it.place) }

    @Composable
    fun routeText(route: String): String = when (val k = routeKind(route)) {
        RouteKind.Follow -> stringResource(R.string.apps_follow)
        RouteKind.Fastest -> stringResource(R.string.apps_fastest)
        RouteKind.Direct -> stringResource(R.string.apps_direct)
        is RouteKind.Country -> "${flagOf(k.code)} ${countryName(k.code, lang)}"
        is RouteKind.Line -> lineChoices.firstOrNull { it.node == k.node }?.let { "${it.flag} ${it.label}".trim() } ?: k.node
        RouteKind.Custom -> stringResource(R.string.apps_country)
    }

    // Pull down to read the apps again.
    Refreshable(refreshing, { scope.launch { refreshing = true; seen = state.apps(); refreshing = false } }) {
        LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    PageHeader(stringResource(R.string.apps_title), subtitle = stringResource(R.string.apps_subtitle)) {
                        SearchButton(stringResource(R.string.per_app_search)) { searching = true }
                    }
                    if (searching || query.isNotEmpty()) {
                        SearchField(query, { query = it }, stringResource(R.string.per_app_search), onClose = { query = ""; searching = false }, Modifier.padding(horizontal = PageGutter))
                    }
                    // Global and direct set every app's choice aside, as on the desktop.
                    val mode = status?.mode
                    if (mode == "global" || mode == "direct") {
                        val done = stringResource(R.string.apps_back_to_rule_done)
                        LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter, vertical = 4.dp)) {
                            Column(
                                Modifier.padding(16.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Text(
                                    stringResource(if (mode == "global") R.string.apps_mode_global else R.string.apps_mode_direct),
                                    style = MaterialTheme.typography.bodyMedium,
                                )
                                GhostButton(stringResource(R.string.apps_back_to_rule), {
                                    scope.launch {
                                        state.act { setMode("rule") }
                                        if (state.error == null) Toasts.ok(done)
                                    }
                                }, enabled = !state.busy)
                            }
                        }
                    }
                    Spacer(Modifier.size(4.dp))
                }
            }
            if (installed != null && rows.isEmpty()) {
                item {
                    EmptyState(
                        R.drawable.lc_app_window,
                        stringResource(R.string.apps_empty),
                        Modifier.padding(horizontal = PageGutter),
                        body = stringResource(if (status?.running == true) R.string.apps_empty_on else R.string.apps_empty_off),
                    )
                }
            }
            if (rows.isNotEmpty() && shown.isEmpty()) {
                item { EmptyState(R.drawable.lc_search, stringResource(R.string.lines_no_match), Modifier.padding(horizontal = PageGutter)) }
            }
            itemsIndexed(shown, key = { _, r -> r.pkg }) { i, r ->
                Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == shown.lastIndex, c.panel, c.line)) {
                    AppItem(r, labels, routeText(r.route), now = r.via?.let { v ->
                        if (v == "DIRECT") stringResource(R.string.apps_via_direct)
                        else placeOf(v, lang, state.regions[v]?.country, state.regions[v]?.city).place.ifEmpty { status?.label(v) ?: v }
                    }) { open = r }
                    if (i != shown.lastIndex) RowDivider(66.dp)
                }
            }
        }
    }

    open?.let { app ->
        val setTexts = mapOf(
            "follow" to stringResource(R.string.apps_set_follow, app.label),
            "auto" to stringResource(R.string.apps_set_auto, app.label),
            "direct" to stringResource(R.string.apps_set_direct, app.label),
        )
        val countryText = { place: String -> context.getString(R.string.apps_set_country, app.label, place) }
        val haptic = rememberHaptic()
        RouteSheet(app, labels, countries, lineChoices, onDismiss = { open = null }) { via, place ->
            haptic()
            open = null
            scope.launch {
                if (state.run { routeApp(app.pkg, via) } != null) {
                    seen = state.apps()
                    Toasts.ok(setTexts[via] ?: countryText(place ?: via))
                }
            }
        }
    }
}

/** An app: icon, name, where it goes now; its choice at the end. */
@Composable
private fun AppItem(r: AppRow, labels: AppLabels, route: String, now: String?, onClick: () -> Unit) {
    val c = linkerColors
    val own = routeKind(r.route) != RouteKind.Follow
    Row(
        Modifier.fillMaxWidth().heightIn(min = 64.dp).clickable(onClick = onClick).padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        AppIconImage(r.pkg, r.label, labels, 38.dp)
        Column(Modifier.weight(1f)) {
            Text(r.label, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                if (now != null) "${stringResource(R.string.apps_now)} $now" else r.pkg,
                style = MaterialTheme.typography.bodySmall,
                color = c.muted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        // The choice, as a quiet pill; one of its own in the accent tint.
        Row(
            Modifier.widthIn(max = 150.dp).clip(CircleShape)
                .background(if (own) c.accent.copy(alpha = 0.12f) else c.wash(0.05f))
                .border(1.dp, if (own) c.accent.copy(alpha = 0.6f) else c.line, CircleShape)
                .padding(start = 12.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                route,
                style = MaterialTheme.typography.labelMedium,
                color = if (own) c.fg else c.muted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            Icon(painterResource(R.drawable.lc_chevron_down), contentDescription = null, tint = c.muted, modifier = Modifier.size(14.dp))
        }
    }
}

/** An app's icon, or its first letter on a quiet square. */
@Composable
internal fun AppIconImage(pkg: String, label: String, labels: AppLabels, size: androidx.compose.ui.unit.Dp) {
    val px = with(LocalDensity.current) { size.roundToPx() }
    val icon = remember(pkg) { labels.icon(pkg, px) }
    if (icon != null) {
        Image(icon, contentDescription = null, modifier = Modifier.size(size).clip(RoundedCornerShape(9.dp)))
    } else {
        Box(Modifier.size(size).clip(RoundedCornerShape(9.dp)).background(linkerColors.wash(0.06f)), contentAlignment = Alignment.Center) {
            Text(label.take(1).uppercase(), style = MaterialTheme.typography.titleSmall, color = linkerColors.muted)
        }
    }
}

/**
 * The route menu (the desktop's RouteControl): the Home choice, the
 * fastest line, direct; then always one country, or always one line.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RouteSheet(
    app: AppRow,
    labels: AppLabels,
    countries: List<Country>,
    lines: List<LineChoice>,
    onDismiss: () -> Unit,
    onPick: (via: String, place: String?) -> Unit,
) {
    val c = linkerColors
    val current = routeKind(app.route)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = c.panel,
        tonalElevation = 0.dp,
    ) {
        LazyColumn(Modifier.navigationBarsPadding(), contentPadding = PaddingValues(bottom = 24.dp)) {
            item {
                Row(Modifier.padding(horizontal = 20.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    AppIconImage(app.pkg, app.label, labels, 32.dp)
                    Column {
                        Text(app.label, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(app.pkg, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            item {
                Column(Modifier.padding(horizontal = 12.dp, vertical = 8.dp).selectableGroup()) {
                    Choice(stringResource(R.string.apps_follow), null, current == RouteKind.Follow) { onPick("follow", null) }
                    Choice(stringResource(R.string.apps_fastest), null, current == RouteKind.Fastest, enabled = countries.isNotEmpty() || lines.isNotEmpty()) { onPick("auto", null) }
                    Choice(stringResource(R.string.apps_direct), null, current == RouteKind.Direct) { onPick("direct", null) }
                }
            }
            if (countries.isNotEmpty()) {
                item { SectionLabel(stringResource(R.string.apps_pick_country), Modifier.padding(start = 24.dp, top = 12.dp, bottom = 4.dp)) }
                item {
                    Column(Modifier.padding(horizontal = 12.dp).selectableGroup()) {
                        for (k in countries) {
                            Choice(
                                k.name, pluralStringResource(R.plurals.apps_nodes, k.lines, k.lines), current == RouteKind.Country(k.code),
                                flag = k.flag,
                            ) { onPick(k.code, k.name) }
                        }
                    }
                }
            }
            if (lines.isNotEmpty()) {
                item { SectionLabel(stringResource(R.string.apps_pick_line), Modifier.padding(start = 24.dp, top = 12.dp, bottom = 4.dp)) }
                item {
                    Column(Modifier.padding(horizontal = 12.dp).selectableGroup()) {
                        for (l in lines) {
                            Choice(l.label, l.place, current == RouteKind.Line(l.node), flag = l.flag.ifEmpty { "🌐" }) { onPick("node:${l.node}", l.label) }
                        }
                    }
                }
            }
        }
    }
}

/** One choice of the route menu: a radio row, the chosen one ticked. */
@Composable
private fun Choice(title: String, detail: String?, selected: Boolean, enabled: Boolean = true, flag: String? = null, onClick: () -> Unit) {
    val c = linkerColors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 52.dp).clip(RoundedCornerShape(12.dp))
            .background(if (selected) c.accent.copy(alpha = 0.10f) else androidx.compose.ui.graphics.Color.Transparent)
            .selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        flag?.let { Flag(it, 20.sp) }
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge, color = if (enabled) c.fg else c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            detail?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        }
        if (selected) ChosenCheck()
    }
}
