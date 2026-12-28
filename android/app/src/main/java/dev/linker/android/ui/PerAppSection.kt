package dev.linker.android.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.Icon
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Checkbox
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import dev.linker.android.AppLabels
import dev.linker.android.AppState
import dev.linker.android.PerApp
import dev.linker.android.PickApp
import dev.linker.android.R
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Per-app VPN: all apps, only the chosen ones, or all but them (the
 * profile's android section, PATCH /v1/settings). Android only.
 */
@Composable
fun PerAppSection(state: AppState, labels: AppLabels) {
    val scope = rememberCoroutineScope()
    // Saveable: a theme or orientation change recreates the screen, and the
    // picker stays open with what was chosen so far.
    var choosing by rememberSaveable { mutableStateOf(false) }
    val p = state.perApp
    LaunchedEffect(Unit) { state.refreshPerApp() }

    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(R.string.per_app_body), style = MaterialTheme.typography.bodySmall, color = linkerColors.muted)
        Segmented(
            listOf(
                "off" to stringResource(R.string.per_app_all),
                "include" to stringResource(R.string.per_app_include),
                "exclude" to stringResource(R.string.per_app_exclude),
            ),
            p.mode,
            { m ->
                // "Only these" needs at least one app: choose them first.
                if (m == "include" && p.apps.isEmpty()) {
                    choosing = true
                } else {
                    scope.launch { state.run { setPerApp(p.copy(mode = m)) } }
                }
            },
            enabled = !state.busy,
        )
        GhostButton(
            pluralStringResource(R.plurals.per_app_choose, p.apps.size, p.apps.size),
            { choosing = true },
            Modifier.fillMaxWidth(),
            enabled = !state.busy,
                    )
    }

    if (choosing) {
        AppPicker(labels, p.apps.toSet(), onDismiss = { choosing = false }) { apps ->
            choosing = false
            // Choosing apps while on "All apps" means limiting the VPN to them.
            val mode = if (p.mode == "off" && apps.isNotEmpty()) "include" else p.mode
            val next = if (apps.isEmpty() && mode == "include") PerApp.Off else PerApp(mode, apps.sorted())
            scope.launch { state.run { setPerApp(next) } }
        }
    }
}

/** The picker's chosen packages, kept across a recreated screen. */
private val ChosenSaver = listSaver<Set<String>, String>(save = { it.toList() }, restore = { it.toSet() })

@Composable
private fun AppPicker(labels: AppLabels, chosen0: Set<String>, onDismiss: () -> Unit, onSave: (List<String>) -> Unit) {
    val context = LocalContext.current
    var apps by remember { mutableStateOf<List<PickApp>?>(null) }
    var chosen by rememberSaveable(stateSaver = ChosenSaver) { mutableStateOf(chosen0) }
    var query by rememberSaveable { mutableStateOf("") }
    // Services and system components (no launcher entry) only when asked
    // for: most people pick apps they open (V2EX #307).
    var showSystem by rememberSaveable { mutableStateOf(false) }
    val focus = LocalFocusManager.current
    LaunchedEffect(Unit) { apps = withContext(Dispatchers.IO) { labels.installed(context.packageName) } }

    val c = linkerColors
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Surface(Modifier.fillMaxSize(), color = c.bg) {
            Column(Modifier.safeDrawingPadding()) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    TextButton(onClick = onDismiss, colors = ButtonDefaults.textButtonColors(contentColor = c.muted)) { Text(stringResource(R.string.cancel)) }
                    Text(
                        stringResource(R.string.per_app_title),
                        style = MaterialTheme.typography.titleMedium,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.weight(1f),
                    )
                    PrimaryButton(stringResource(R.string.save), { onSave(chosen.toList()) }, Modifier.padding(end = 8.dp))
                }
                LinkerTextField(
                    value = query, onValueChange = { query = it }, singleLine = true,
                    placeholder = stringResource(R.string.per_app_search),
                    leadingIcon = { Icon(painterResource(R.drawable.lc_search), contentDescription = null, modifier = Modifier.size(20.dp)) },
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                    keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }),
                    modifier = Modifier.fillMaxWidth().padding(horizontal = PageGutter),
                )
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = PageGutter).padding(top = 8.dp)
                        .toggleable(value = showSystem, role = Role.Switch) { showSystem = it }
                        .padding(horizontal = 4.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(stringResource(R.string.per_app_show_system), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                    LinkerSwitch(showSystem, null)
                }
                val needle = query.trim().lowercase()
                val all = apps.orEmpty()
                // A chosen app stays on the list, checked, even when hidden
                // (a system app with the switch off) or not visible to this
                // build at all (its package name then).
                val known = all.map { it.pkg }.toSet()
                val unseen = chosen.filter { it !in known }.map { PickApp(it, labels.label(it) ?: it, system = true) }
                // Chosen apps first, then the apps people open, then system
                // apps; each by name.
                val list = (all + unseen)
                    .filter { showSystem || !it.system || it.pkg in chosen }
                    .filter { needle.isEmpty() || needle in it.label.lowercase() || needle in it.pkg.lowercase() }
                    .sortedWith(compareBy({ it.pkg !in chosen }, { it.system }))
                LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(vertical = 12.dp)) {
                    itemsIndexed(list, key = { _, it -> it.pkg }) { i, app ->
                        val pkg = app.pkg
                        val on = pkg in chosen
                        Column(Modifier.padding(horizontal = PageGutter).cardItem(i == 0, i == list.lastIndex, c.panel, c.line)) {
                            Row(
                                Modifier.fillMaxWidth()
                                    .toggleable(value = on, role = Role.Checkbox) { chosen = if (it) chosen + pkg else chosen - pkg }
                                    .padding(horizontal = 16.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                val px = with(LocalDensity.current) { 36.dp.roundToPx() }
                                val icon = remember(pkg) { labels.icon(pkg, px) }
                                if (icon != null) Image(icon, null, Modifier.size(36.dp).clip(RoundedCornerShape(8.dp)))
                                Column(Modifier.weight(1f)) {
                                    Text(app.label, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        if (app.system) Tag(stringResource(R.string.per_app_system), c.muted)
                                        Text(pkg, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                                    }
                                }
                                Checkbox(
                                    checked = on, onCheckedChange = null,
                                    colors = CheckboxDefaults.colors(checkedColor = c.accent, checkmarkColor = c.onAccent, uncheckedColor = c.soft),
                                )
                            }
                            if (i != list.lastIndex) RowDivider(64.dp)
                        }
                    }
                }
            }
        }
    }
}
