package dev.linker.android.ui

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.AppLabels
import dev.linker.android.AppState
import dev.linker.android.R
import dev.linker.android.SCOPE_ALL
import dev.linker.android.SCOPE_SUB
import dev.linker.android.Subscription
import dev.linker.android.orphanScopes
import dev.linker.android.overrideScope
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.OffsetDateTime

private const val SOURCE_URL = "https://github.com/chenhg5/linker"

private sealed interface Dialog {
    data class Remove(val name: String) : Dialog
}

/**
 * Settings: subscriptions (add, update, remove), adding lines from links
 * or a QR code, per-app VPN, rules and modules, connecting automatically,
 * appearance, the guide and about. Desktop counterparts: Subscriptions.tsx,
 * the import dialog and Settings.tsx. Sections are cards under small
 * uppercase labels, as the desktop's settings page.
 */
@Composable
fun SettingsScreen(
    state: AppState,
    labels: AppLabels,
    mode: ThemeMode = ThemeMode.System,
    onMode: (ThemeMode) -> Unit = {},
    onOpenGuide: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val c = linkerColors
    var dialog by remember { mutableStateOf<Dialog?>(null) }
    var adding by remember { mutableStateOf<AddLines?>(null) }
    // A read-only subpage: rules or modules.
    var page by rememberSaveable { mutableStateOf<String?>(null) }
    // Remembered before a subpage takes the screen, so Back returns to the
    // row the person left from, not to the top (V2EX #214).
    val scroll = rememberScrollState()
    when (page) {
        "rules" -> return RulesScreen(state) { page = null }
        "modules" -> return ModulesScreen(state) { page = null }
        "requests" -> return RequestsScreen(state, labels) { page = null }
        "usage" -> return UsageScreen(state, labels) { page = null }
        "assistant" -> return AssistantScreen(state) { page = null }
    }
    page?.takeIf { it.startsWith("ovr:") }?.let { return OverridesScreen(state, it.removePrefix("ovr:")) { page = null } }

    LaunchedEffect(Unit) { state.refreshSubscriptions() }

    Column(
        Modifier.verticalScroll(scroll).padding(bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        PageHeader(stringResource(R.string.nav_settings))

        Section(stringResource(R.string.sub_title), stringResource(R.string.sub_subtitle)) {
            val subs = state.subscriptions
            // Overrides for every subscription, and those whose subscription
            // is gone, above the subscriptions as on the desktop and iOS: only
            // when there are some.
            overrideScope(state.overrides, SCOPE_ALL)?.let { o ->
                OverrideScopeRow(stringResource(R.string.ovr_scope_all), o) { page = "ovr:$SCOPE_ALL" }
                RowDivider()
            }
            orphanScopes(state.overrides, subs.map { it.name }).forEach { name ->
                val sub = SCOPE_SUB + name
                overrideScope(state.overrides, sub)?.let { o ->
                    OverrideScopeRow(name, o, note = stringResource(R.string.ovr_orphan)) { page = "ovr:$sub" }
                    RowDivider()
                }
            }
            if (subs.isEmpty()) {
                Row(Modifier.padding(16.dp), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    IconBadge(R.drawable.lc_rss, tint = c.muted, size = 36.dp)
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(stringResource(R.string.sub_empty), style = MaterialTheme.typography.titleSmall)
                        Text(stringResource(R.string.sub_empty_body), style = MaterialTheme.typography.bodySmall, color = c.muted)
                    }
                }
            } else {
                subs.forEach { s ->
                    val update = { scope.launch { state.run { updateSubscriptions(listOf(s.name)) } }; Unit }
                    val remove = { dialog = Dialog.Remove(s.name) }
                    // Swipe right to update, left to remove (it asks first), as
                    // the phone spec has it; the row's own button stays.
                    SwipeRow(
                        start = SwipeAction(stringResource(R.string.sub_update_one, s.name), R.drawable.lc_refresh_cw, c.accent2, update),
                        end = SwipeAction(stringResource(R.string.sub_remove), R.drawable.lc_trash_2, c.bad, remove),
                    ) {
                        SubscriptionRow(s, enabled = !state.busy, onUpdate = update, onRemove = remove)
                    }
                    // Its overrides (read only), when it has some.
                    val sub = SCOPE_SUB + s.name
                    overrideScope(state.overrides, sub)?.let { o -> OverrideScopeRow(null, o, indent = true) { page = "ovr:$sub" } }
                    RowDivider()
                }
                Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp)) {
                    LinkButton(stringResource(R.string.sub_update_all), { scope.launch { state.run { updateSubscriptions() } } }, enabled = !state.busy)
                }
                RowDivider(0.dp)
            }
            Column(Modifier.padding(16.dp)) {
                AddLinesButtons(enabled = !state.busy) { adding = it }
            }
        }

        Section(stringResource(R.string.per_app_title)) { PerAppSection(state, labels) }


        Section(stringResource(R.string.auto_title)) { AutoConnectSection(state) }

        Section(stringResource(R.string.set_theme)) {
            AppearanceSection(state, mode, onMode)
        }

        // The desktop's AI assistant page (docs/assistant.md).
        Section(stringResource(R.string.ag_title)) {
            NavRow(stringResource(R.string.ag_title), icon = R.drawable.lc_sparkles) { page = "assistant" }
        }

        // Advanced, as on the desktop: Requests, and the rules and modules,
        // read only (edited on a computer).
        Section(stringResource(R.string.nav_advanced)) {
            NavRow(stringResource(R.string.stats_title), icon = R.drawable.lc_bar_chart) { page = "usage" }
            RowDivider(50.dp)
            NavRow(stringResource(R.string.nav_requests), icon = R.drawable.lc_radio) { page = "requests" }
            RowDivider(50.dp)
            NavRow(stringResource(R.string.rules_title), icon = R.drawable.lc_list_ordered) { page = "rules" }
            RowDivider(50.dp)
            NavRow(stringResource(R.string.mod_title), icon = R.drawable.lc_puzzle) { page = "modules" }
        }

        Section(stringResource(R.string.onb_reopen)) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(stringResource(R.string.onb_reopen_hint), style = MaterialTheme.typography.bodySmall, color = c.muted)
                GhostButton(stringResource(R.string.onb_reopen_button), onOpenGuide)
            }
        }

        Section(stringResource(R.string.about_title)) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Box(Modifier.size(28.dp).background(c.fg, RoundedCornerShape(8.dp)), contentAlignment = Alignment.Center) {
                        Icon(painterResource(R.drawable.ic_logo_mark), contentDescription = null, tint = c.bg, modifier = Modifier.size(15.dp))
                    }
                    Text("Linker ${state.status?.version.orEmpty()}", style = MaterialTheme.typography.titleSmall.merge(Numeric))
                }
                Text(stringResource(R.string.about_license), style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
            RowDivider(0.dp)
            NavRow(stringResource(R.string.about_source), icon = R.drawable.lc_link) {
                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(SOURCE_URL)))
            }
        }
    }

    AddLinesDialogs(state, adding) { adding = it }
    when (val d = dialog) {
        is Dialog.Remove -> LinkerDialog(
            onDismiss = { dialog = null },
            title = null,
            confirm = stringResource(R.string.sub_remove),
            onConfirm = { dialog = null; scope.launch { state.run { removeSubscription(d.name) } } },
            destructive = true,
        ) { Text(stringResource(R.string.sub_remove_confirm, d.name), style = MaterialTheme.typography.bodyMedium) }
        null -> {}
    }
}

/** A settings group: its label, then a card (the desktop's .label above a .card). */
@Composable
private fun Section(title: String?, subtitle: String? = null, content: @Composable () -> Unit) {
    Column(Modifier.padding(horizontal = PageGutter).padding(top = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (title != null) {
            Column(Modifier.padding(horizontal = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                SectionLabel(title)
                subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linkerColors.muted) }
            }
        }
        LinkerCard(Modifier.fillMaxWidth()) { content() }
    }
}

/**
 * Light, dark or the phone's choice (kept on this phone), and the accent
 * colour, which Linker keeps (docs/appearance.md): the swatches show each
 * colour in this theme, the chosen one ringed.
 */
@Composable
private fun AppearanceSection(state: AppState, mode: ThemeMode, onMode: (ThemeMode) -> Unit) {
    val c = linkerColors
    val scope = rememberCoroutineScope()
    val current = linkerColors.accentChoice
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Segmented(
            listOf(
                ThemeMode.System to stringResource(R.string.set_theme_system),
                ThemeMode.Light to stringResource(R.string.set_theme_light),
                ThemeMode.Dark to stringResource(R.string.set_theme_dark),
            ),
            mode,
            onMode,
        )
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(stringResource(R.string.set_accent), style = MaterialTheme.typography.bodyLarge)
            Text(stringResource(R.string.set_accent_hint), style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
        Row(Modifier.fillMaxWidth().selectableGroup(), horizontalArrangement = Arrangement.SpaceBetween) {
            for (a in Accent.entries) {
                val on = a == current
                val name = stringResource(a.label)
                Column(
                    Modifier.weight(1f)
                        .clip(RoundedCornerShape(10.dp))
                        .selectable(selected = on, enabled = state.status != null, role = Role.RadioButton) {
                            if (!on) scope.launch { state.chooseAccent(a.id) }
                        }
                        .padding(vertical = 6.dp)
                        .semantics(mergeDescendants = true) { contentDescription = name },
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    val swatch = if (c.dark) a.dark else a.light
                    Box(
                        Modifier.size(36.dp)
                            .border(2.dp, if (on) swatch else Color.Transparent, CircleShape)
                            .padding(4.dp)
                            .background(swatch, CircleShape),
                        contentAlignment = Alignment.Center,
                    ) {
                        if (on) Icon(painterResource(R.drawable.lc_check), contentDescription = null, tint = c.bg, modifier = Modifier.size(14.dp))
                    }
                    Text(
                        name,
                        style = MaterialTheme.typography.labelSmall,
                        color = if (on) c.fg else c.muted,
                        maxLines = 2,
                        textAlign = TextAlign.Center,
                    )
                }
            }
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
private fun SubscriptionRow(s: Subscription, enabled: Boolean, onUpdate: () -> Unit, onRemove: () -> Unit) {
    val c = linkerColors
    Row(
        Modifier.fillMaxWidth().combinedClickable(enabled = enabled, onClick = onUpdate, onLongClick = onRemove)
            .padding(start = 16.dp, end = 4.dp, top = 10.dp, bottom = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Icon(painterResource(R.drawable.lc_rss), contentDescription = null, tint = c.muted, modifier = Modifier.size(18.dp))
        Column(Modifier.weight(1f)) {
            Text(s.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(pluralStringResource(R.plurals.sub_line, s.nodes, s.nodes, ago(s.updatedAt)), style = MaterialTheme.typography.bodySmall, color = c.muted)
            when {
                s.updatedAt == null && s.lastError != null -> Text(stringResource(R.string.sub_never_ok), style = MaterialTheme.typography.bodySmall, color = c.bad)
                s.lastError != null -> Text(s.lastError, style = MaterialTheme.typography.bodySmall, color = c.warn, maxLines = 2)
            }
        }
        TextButton(onClick = onRemove, enabled = enabled, colors = ButtonDefaults.textButtonColors(contentColor = c.muted)) {
            Text(stringResource(R.string.sub_remove), style = MaterialTheme.typography.labelLarge)
        }
    }
}
