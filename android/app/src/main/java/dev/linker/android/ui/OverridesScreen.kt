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
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.ui.res.painterResource
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.AppState
import dev.linker.android.Override
import dev.linker.android.OverrideScope
import dev.linker.android.OverrideStatus
import dev.linker.android.OverrideWarning
import dev.linker.android.R
import dev.linker.android.SCOPE_ALL
import dev.linker.android.SCOPE_SUB
import dev.linker.android.overrideStatus

// Subscription overrides, read only: they are edited in Linker on a
// computer (web/src/components/Overrides.tsx). No switches, no editing,
// no reordering here.

/** A row under the subscriptions: how many overrides a scope has; a tap lists them. */
@Composable
fun OverrideScopeRow(title: String?, s: OverrideScope, note: String? = null, indent: Boolean = false, onClick: () -> Unit) {
    val tones = LocalTones.current
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(start = if (indent) 46.dp else 16.dp, end = 12.dp, top = if (indent) 0.dp else 10.dp, bottom = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            title?.let { Text(it, style = MaterialTheme.typography.bodyLarge) }
            Text(
                if (s.off > 0) {
                    pluralStringResource(R.plurals.ovr_count_off, s.count, s.count, s.off.toString())
                } else {
                    pluralStringResource(R.plurals.ovr_count, s.count, s.count)
                },
                style = if (title == null) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodySmall,
                color = if (title == null) linkerColors.accent2 else linkerColors.muted,
            )
            note?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = tones.warn) }
        }
        if (s.warnings) {
            Icon(painterResource(R.drawable.lc_triangle_alert), contentDescription = stringResource(R.string.ovr_has_warnings), tint = tones.warn, modifier = Modifier.size(18.dp))
        }
        Icon(painterResource(R.drawable.lc_chevron_right), contentDescription = null, tint = linkerColors.soft, modifier = Modifier.size(18.dp))
    }
}

/** One scope's overrides, in the order they apply. */
@Composable
fun OverridesScreen(state: AppState, scope: String, onBack: () -> Unit) {
    LaunchedEffect(Unit) { state.refreshSubscriptions() }
    val sub = scope.removePrefix(SCOPE_SUB)
    val title = if (scope == SCOPE_ALL) stringResource(R.string.ovr_all_title) else stringResource(R.string.ovr_sub_title, sub)
    val orphan = scope != SCOPE_ALL && state.subscriptions.none { it.name == sub }
    val mine = state.overrides.filter { it.scope == scope }
    LazyColumn(contentPadding = PaddingValues(bottom = 24.dp)) {
        item { PageTitle(title, onBack) }
        if (orphan) item { Hint(stringResource(R.string.ovr_orphan)) }
        if (mine.isEmpty()) item { EmptyState(R.drawable.lc_layers, stringResource(R.string.ovr_empty), modifier = Modifier.padding(PageGutter)) }
        itemsIndexed(mine, key = { _, o -> o.name }) { i, o ->
            val c = linkerColors
            Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == mine.lastIndex, c.panel, c.line)) {
                OverrideRow(o)
                if (i != mine.lastIndex) RowDivider()
            }
        }
        item { Hint(stringResource(R.string.ovr_phone_read_only)) }
    }
}

@Composable
private fun OverrideRow(o: Override) {
    val tones = LocalTones.current
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Text(o.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(statusText(overrideStatus(o)), style = MaterialTheme.typography.bodySmall, color = linkerColors.muted)
        o.warnings.forEach { w ->
            val bad = w.code == "override.insecure" || w.code == "override.via_plaintext"
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.Top) {
                Icon(painterResource(R.drawable.lc_triangle_alert), contentDescription = null, tint = if (bad) tones.bad else tones.warn, modifier = Modifier.size(14.dp).padding(top = 2.dp))
                Text(warningText(w), style = MaterialTheme.typography.bodySmall, color = if (bad) tones.bad else tones.warn)
            }
        }
    }
}

/** The desktop's status line: off, waiting for its subscription, or what it changes. */
@Composable
private fun statusText(s: OverrideStatus): String = when (s) {
    OverrideStatus.Off -> stringResource(R.string.ovr_off_hint)
    OverrideStatus.Inactive -> stringResource(R.string.ovr_inactive)
    OverrideStatus.Nothing -> stringResource(R.string.ovr_ops_none)
    is OverrideStatus.Ops -> listOfNotNull(
        s.rules.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.ovr_ops_rules, it, it) },
        s.nodes.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.ovr_ops_nodes, it, it) },
        s.groups.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.ovr_ops_groups, it, it) },
    ).joinToString(" · ")
}

/** A warning in the desktop's words (the API's English text for a code without words), then its node. */
@Composable
private fun warningText(w: OverrideWarning): String {
    val words = when (w.code.removePrefix("override.")) {
        "no_match" -> stringResource(R.string.ovr_warn_no_match)
        "scope_missing" -> stringResource(R.string.ovr_warn_scope_missing)
        "field_unsupported" -> stringResource(R.string.ovr_warn_field_unsupported)
        "insecure" -> stringResource(R.string.ovr_warn_insecure)
        "name_taken" -> stringResource(R.string.ovr_warn_name_taken)
        "header_skipped" -> stringResource(R.string.ovr_warn_header_skipped)
        "via_plaintext" -> stringResource(R.string.ovr_warn_via_plaintext)
        "no_diff" -> stringResource(R.string.ovr_warn_no_diff)
        else -> w.text
    }
    return if (w.node != null) "$words (${w.node})" else words
}
