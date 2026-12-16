package dev.linker.android.ui

import android.content.ClipboardManager
import android.content.Intent
import android.net.Uri
import android.widget.Toast
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import dev.linker.android.AppLabels
import dev.linker.android.AppState
import dev.linker.android.R
import dev.linker.android.SCOPE_ALL
import dev.linker.android.SCOPE_SUB
import dev.linker.android.Subscription
import dev.linker.android.orphanScopes
import dev.linker.android.overrideScope
import dev.linker.android.looksLikeSubscription
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.OffsetDateTime

private const val SOURCE_URL = "https://github.com/chenhg5/linker"

private sealed interface Dialog {
    data class Remove(val name: String) : Dialog
}

/**
 * Settings: subscriptions (add, update, remove), adding lines from links,
 * and about. Desktop counterparts: Subscriptions.tsx and the import dialog.
 */
@Composable
fun SettingsScreen(state: AppState, labels: AppLabels, onOpenGuide: () -> Unit = {}) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var dialog by remember { mutableStateOf<Dialog?>(null) }
    var adding by remember { mutableStateOf<AddLines?>(null) }
    val toast = { text: String -> Toast.makeText(context, text, Toast.LENGTH_SHORT).show() }
    // A read-only subpage: rules or modules.
    var page by rememberSaveable { mutableStateOf<String?>(null) }
    when (page) {
        "rules" -> return RulesScreen(state) { page = null }
        "modules" -> return ModulesScreen(state) { page = null }
    }
    page?.takeIf { it.startsWith("ovr:") }?.let { return OverridesScreen(state, it.removePrefix("ovr:")) { page = null } }

    LaunchedEffect(Unit) { state.refreshSubscriptions() }

    Column(
        Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 16.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text(stringResource(R.string.nav_settings), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)

        Section(stringResource(R.string.sub_title), stringResource(R.string.sub_subtitle)) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(onClick = { adding = AddLines.Sub() }, enabled = !state.busy) { Text(stringResource(R.string.add_subscription)) }
                OutlinedButton(onClick = { adding = AddLines.Paste }, enabled = !state.busy) { Text(stringResource(R.string.paste_links)) }
            }
            val subs = state.subscriptions
            // Overrides for every subscription, and those whose subscription
            // is gone, above the subscriptions as on the desktop and iOS: only
            // when there are some.
            overrideScope(state.overrides, SCOPE_ALL)?.let { o ->
                OverrideScopeRow(stringResource(R.string.ovr_scope_all), o) { page = "ovr:$SCOPE_ALL" }
                HorizontalDivider()
            }
            orphanScopes(state.overrides, subs.map { it.name }).forEach { name ->
                val sub = SCOPE_SUB + name
                overrideScope(state.overrides, sub)?.let { o ->
                    OverrideScopeRow(name, o, note = stringResource(R.string.ovr_orphan)) { page = "ovr:$sub" }
                    HorizontalDivider()
                }
            }
            if (subs.isEmpty()) {
                Text(stringResource(R.string.sub_empty), style = MaterialTheme.typography.titleSmall)
                Text(stringResource(R.string.sub_empty_body), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                subs.forEachIndexed { i, s ->
                    if (i > 0) HorizontalDivider()
                    SubscriptionRow(
                        s,
                        onUpdate = { scope.launch { state.run { updateSubscriptions(listOf(s.name)) } } },
                        onRemove = { dialog = Dialog.Remove(s.name) },
                    )
                    // Its overrides (read only), when it has some.
                    val sub = SCOPE_SUB + s.name
                    overrideScope(state.overrides, sub)?.let { o -> OverrideScopeRow(null, o, indent = true) { page = "ovr:$sub" } }
                }
                TextButton(onClick = { scope.launch { state.run { updateSubscriptions() } } }, enabled = !state.busy) {
                    Text(stringResource(R.string.sub_update_all))
                }
            }
        }

        Section(stringResource(R.string.per_app_title), null) { PerAppSection(state, labels) }

        // Rules and modules, read only: edited on the desktop.
        Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer), modifier = Modifier.fillMaxWidth()) {
            NavRow(stringResource(R.string.rules_title)) { page = "rules" }
            HorizontalDivider()
            NavRow(stringResource(R.string.mod_title)) { page = "modules" }
        }

        Section(stringResource(R.string.auto_title), null) { AutoConnectSection(state) }

        Section(stringResource(R.string.onb_reopen), stringResource(R.string.onb_reopen_hint)) {
            OutlinedButton(onClick = onOpenGuide) { Text(stringResource(R.string.onb_reopen_button)) }
        }

        Section(stringResource(R.string.about_title), null) {
            Text("Linker ${state.status?.version.orEmpty()}", style = MaterialTheme.typography.bodyLarge)
            Text(stringResource(R.string.about_license), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            TextButton(onClick = { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(SOURCE_URL))) }) {
                Text(stringResource(R.string.about_source))
            }
        }

        state.error?.let { Text(stringResource(R.string.start_failed, it), color = MaterialTheme.colorScheme.error) }
    }

    AddLinesDialogs(state, adding) { adding = it }
    when (val d = dialog) {
        is Dialog.Remove -> AlertDialog(
            onDismissRequest = { dialog = null },
            text = { Text(stringResource(R.string.sub_remove_confirm, d.name)) },
            confirmButton = {
                TextButton(onClick = { dialog = null; scope.launch { state.run { removeSubscription(d.name) } } }) {
                    Text(stringResource(R.string.sub_remove))
                }
            },
            dismissButton = { TextButton(onClick = { dialog = null }) { Text(stringResource(R.string.cancel)) } },
        )
        null -> {}
    }
}

/** A row that opens a subpage. */
@Composable
private fun NavRow(title: String, onClick: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(title, style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
        Text("›", style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun Section(title: String, subtitle: String?, content: @Composable () -> Unit) {
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            content()
        }
    }
}

/** "3 min ago" with the desktop's words, or "never". */
@Composable
private fun ago(iso: String?): String {
    val at = iso?.let { runCatching { OffsetDateTime.parse(it) }.getOrNull() } ?: return stringResource(R.string.sub_never)
    val m = Duration.between(at, OffsetDateTime.now()).toMinutes()
    return when {
        m < 1 -> stringResource(R.string.sub_just_now)
        m < 60 -> stringResource(R.string.sub_min, m.toString())
        m < 60 * 24 -> stringResource(R.string.sub_hour, (m / 60).toString())
        else -> stringResource(R.string.sub_day, (m / 60 / 24).toString())
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun SubscriptionRow(s: Subscription, onUpdate: () -> Unit, onRemove: () -> Unit) {
    val tones = LocalTones.current
    Row(
        Modifier.fillMaxWidth().combinedClickable(onClick = onUpdate, onLongClick = onRemove).padding(vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(s.name, style = MaterialTheme.typography.bodyLarge)
            Text(pluralStringResource(R.plurals.sub_line, s.nodes, s.nodes, ago(s.updatedAt)), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            when {
                s.updatedAt == null && s.lastError != null -> Text(stringResource(R.string.sub_never_ok), style = MaterialTheme.typography.bodySmall, color = tones.bad)
                s.lastError != null -> Text(s.lastError, style = MaterialTheme.typography.bodySmall, color = tones.warn, maxLines = 2)
            }
        }
        TextButton(onClick = onRemove) { Text(stringResource(R.string.sub_remove)) }
    }
}

