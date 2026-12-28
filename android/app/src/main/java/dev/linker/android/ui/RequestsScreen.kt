package dev.linker.android.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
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
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.AppLabels
import dev.linker.android.AppState
import dev.linker.android.R
import dev.linker.android.Request
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.OffsetDateTime

/** The translated reason of a failed connection (reason.conn.* on the desktop). */
fun reasonText(code: String?): Int? = when (code) {
    "conn.timeout" -> R.string.conn_timeout
    "conn.refused" -> R.string.conn_refused
    "conn.dns" -> R.string.conn_dns
    "conn.tls" -> R.string.conn_tls
    "conn.closed" -> R.string.conn_closed
    "conn.unreachable" -> R.string.conn_unreachable
    "conn.failed" -> R.string.conn_failed
    null -> null
    else -> R.string.conn_failed
}

/** A duration as people read it: 12s, 3m 5s, 2h 4m. */
fun shortDuration(d: Duration): String {
    val s = d.seconds.coerceAtLeast(0)
    return when {
        s < 60 -> "${s}s"
        s < 3600 -> "${s / 60}m ${s % 60}s"
        else -> "${s / 3600}h ${(s % 3600) / 60}m"
    }
}

/** Bytes as people read them. */
fun bytes(n: Long): String = when {
    n < 1000 -> "$n B"
    n < 1_000_000 -> "%.1f KB".format(n / 1000.0)
    n < 1_000_000_000 -> "%.1f MB".format(n / 1_000_000.0)
    else -> "%.2f GB".format(n / 1_000_000_000.0)
}

private fun durationOf(r: Request): Duration? = runCatching {
    val start = OffsetDateTime.parse(r.start)
    val end = r.end?.let { OffsetDateTime.parse(it) } ?: OffsetDateTime.now()
    Duration.between(start, end)
}.getOrNull()

/**
 * Requests: open and recent connections, which app, which rule and line,
 * and why one failed. Desktop counterpart: web/src/pages/Requests.tsx.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun RequestsScreen(state: AppState, labels: AppLabels, onBack: (() -> Unit)? = null) {
    val scope = rememberCoroutineScope()
    var filter by rememberSaveable { mutableStateOf("all") } // all | active | failed
    var query by rememberSaveable { mutableStateOf("") }
    var searching by rememberSaveable { mutableStateOf(false) }
    var list by remember { mutableStateOf<List<Request>?>(null) }
    // Why the list could not be read, until it can; "Try again" reads it now.
    var failed by remember { mutableStateOf<String?>(null) }
    var attempt by remember { mutableStateOf(0) }
    var refreshing by remember { mutableStateOf(false) }
    var open by remember { mutableStateOf<Request?>(null) }
    val running = state.status?.running == true

    LaunchedEffect(filter, query, attempt) {
        while (true) {
            state.requests(filter.takeIf { it != "all" }, query)
                .onSuccess { list = it; failed = null }
                .onFailure { failed = it.message ?: it.toString() }
            refreshing = false
            delay(2000)
        }
    }

    val c = linkerColors
    // Pull down to read the requests again now.
    Refreshable(refreshing, { refreshing = true; attempt++ }) {
        LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    PageHeader(stringResource(R.string.nav_requests), subtitle = stringResource(R.string.req_subtitle), onBack = onBack) {
                        SearchButton(stringResource(R.string.req_filter)) { searching = true }
                        if (list.orEmpty().any { it.active }) {
                            LinkButton(stringResource(R.string.req_close_all), { scope.launch { state.act { closeConnection(null) } } })
                        }
                    }
                    Segmented(
                        listOf(
                            "all" to stringResource(R.string.all),
                            "active" to stringResource(R.string.req_active),
                            "failed" to stringResource(R.string.req_failed),
                        ),
                        filter,
                        { filter = it },
                        Modifier.padding(horizontal = PageGutter),
                    )
                    if (searching || query.isNotEmpty()) {
                        SearchField(query, { query = it }, stringResource(R.string.req_filter), onClose = { query = ""; searching = false }, Modifier.padding(horizontal = PageGutter))
                    }
                    Spacer(Modifier.size(2.dp))
                }
            }
            val rows = list
            // Loading: one muted line; failed: the reason and Try again (the desktop's PageLoad).
            if (rows == null) {
                item {
                    val why = failed
                    if (why == null) {
                        Text(stringResource(R.string.page_loading), style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = PageGutter + 4.dp, vertical = 8.dp))
                    } else {
                        LinkerCard(Modifier.fillMaxWidth().padding(horizontal = PageGutter)) {
                            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                Text(stringResource(R.string.page_load_failed, why), style = MaterialTheme.typography.bodyMedium)
                                GhostButton(stringResource(R.string.page_retry), { attempt++ })
                            }
                        }
                    }
                }
            }
            if (rows != null && rows.isEmpty()) {
                item {
                    val filtered = query.isNotBlank() || filter != "all"
                    EmptyState(
                        if (filtered) R.drawable.lc_search else R.drawable.lc_radio,
                        stringResource(if (filtered) R.string.req_no_match else R.string.req_empty),
                        Modifier.padding(horizontal = PageGutter, vertical = 4.dp),
                        body = if (filtered) null else stringResource(if (running) R.string.req_empty_on else R.string.req_empty_off),
                    )
                }
            }
            val shown = rows.orEmpty()
            itemsIndexed(shown, key = { _, r -> r.id }) { i, r ->
                Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == shown.lastIndex, c.panel, c.line)) {
                    // Swipe an open connection left to close it, as the details' button does.
                    SwipeRow(
                        end = if (r.active) SwipeAction(stringResource(R.string.req_close), R.drawable.lc_x, c.bad) {
                            scope.launch { state.act { closeConnection(r.id) } }
                        } else null,
                    ) {
                        RequestRow(r, labels) { open = r }
                    }
                    if (i != shown.lastIndex) RowDivider(64.dp)
                }
            }
        }
    }

    open?.let { r ->
        ModalBottomSheet(onDismissRequest = { open = null }, containerColor = c.panel, tonalElevation = 0.dp) {
            RequestDetails(r, labels) {
                scope.launch { state.act { closeConnection(r.id) } }
                open = null
            }
        }
    }
}

@Composable
private fun AppIcon(pkg: String?, label: String, labels: AppLabels) {
    val px = with(LocalDensity.current) { 36.dp.roundToPx() }
    val icon = remember(pkg) { pkg?.let { labels.icon(it, px) } }
    if (icon != null) {
        Image(icon, contentDescription = null, modifier = Modifier.size(36.dp).clip(RoundedCornerShape(8.dp)))
    } else {
        Box(Modifier.size(36.dp).clip(RoundedCornerShape(8.dp)).background(linkerColors.wash(0.06f)), contentAlignment = Alignment.Center) {
            Text(label.take(1).uppercase(), style = MaterialTheme.typography.titleSmall, color = linkerColors.muted)
        }
    }
}

@Composable
private fun appName(r: Request, labels: AppLabels): String =
    r.pkg?.let { labels.label(it) } ?: r.app ?: r.process ?: stringResource(R.string.req_unknown_app)

@Composable
private fun RequestRow(r: Request, labels: AppLabels, onClick: () -> Unit) {
    val tones = LocalTones.current
    val app = appName(r, labels)
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        AppIcon(r.pkg, app, labels)
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (r.active) Box(Modifier.size(7.dp).clip(CircleShape).background(tones.good))
                Text(r.target, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Text(
                "$app · ${r.line ?: stringResource(R.string.req_via_direct)}",
                style = MaterialTheme.typography.bodySmall, color = linkerColors.muted,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
        val reason = reasonText(r.errorCode)
        if (reason != null) {
            Text(stringResource(reason), style = MaterialTheme.typography.bodySmall, color = tones.bad, maxLines = 2)
        } else {
            Text(bytes(r.upload + r.download), style = MaterialTheme.typography.bodySmall.merge(Numeric), color = linkerColors.muted)
        }
    }
}

@Composable
private fun RequestDetails(r: Request, labels: AppLabels, onClose: () -> Unit) {
    val tones = LocalTones.current
    Column(Modifier.padding(horizontal = 24.dp).padding(bottom = 32.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Text(stringResource(R.string.req_details), style = MaterialTheme.typography.titleLarge)
        Detail(stringResource(R.string.req_target), listOfNotNull(r.target, r.destIp?.takeIf { it != r.host }).joinToString("\n"))
        Detail(stringResource(R.string.req_app), appName(r, labels))
        Detail(stringResource(R.string.req_rule), r.rule.ifEmpty { "—" })
        Detail(stringResource(R.string.home_line), if (r.line == null) stringResource(R.string.req_via_direct) else r.chain.joinToString(" → "))
        Detail(stringResource(R.string.req_traffic), "↑ ${bytes(r.upload)}  ↓ ${bytes(r.download)}")
        durationOf(r)?.let {
            Detail(stringResource(R.string.req_started), stringResource(if (r.active) R.string.req_open_for else R.string.req_closed_after, shortDuration(it)))
        }
        reasonText(r.errorCode)?.let { Detail(stringResource(R.string.req_error), stringResource(it), tones.bad) }
        if (r.active) GhostButton(stringResource(R.string.req_close), onClose, Modifier.fillMaxWidth(), tone = tones.bad, icon = R.drawable.lc_x)
    }
}

@Composable
private fun Detail(label: String, value: String, color: androidx.compose.ui.graphics.Color = MaterialTheme.colorScheme.onSurface) {
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        SectionLabel(label)
        Text(value, style = MaterialTheme.typography.bodyLarge, color = color)
    }
}
