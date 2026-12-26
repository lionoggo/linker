package dev.linker.android

import android.Manifest
import android.app.Activity
import android.content.pm.PackageManager
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.compose.BackHandler
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import dev.linker.android.ui.Accent
import dev.linker.android.ui.Appearance
import dev.linker.android.ui.AddLines
import dev.linker.android.ui.AddLinesDialogs
import dev.linker.android.ui.AppsScreen
import dev.linker.android.ui.HomeScreen
import dev.linker.android.ui.GroupScreen
import dev.linker.android.ui.LinesScreen
import dev.linker.android.ui.OnboardingScreen
import dev.linker.android.ui.SettingsScreen
import dev.linker.android.ui.LinkerTheme
import dev.linker.android.ui.ThemeMode
import dev.linker.android.ui.ToastHost
import dev.linker.android.ui.Toasts
import androidx.compose.ui.Alignment
import dev.linker.android.ui.linkerColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * The app: Home, Lines, Requests and Settings in a bottom bar
 * (docs/android-plan.md §5).
 */
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        // Edge to edge: the app draws behind the system bars and pads its
        // content (LinkerTheme sets the bars' icons for light or dark).
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        val state = AppState((application as LinkerApplication).manager)
        val labels = AppLabels(this)
        setContent {
            // The accent Linker keeps (GET /v1/status), as the desktop app and
            // the web UI show it; the last one seen paints until it answers.
            val context = LocalContext.current
            var mode by remember { mutableStateOf(Appearance.theme(context)) }
            val cached = remember { Appearance.cachedAccent(context) }
            val accent = Accent.of(state.choosingAccent ?: state.status?.accent ?: cached.id)
            LaunchedEffect(state.status?.accent) {
                state.status?.accent?.let { Appearance.cacheAccent(context, Accent.of(it)) }
            }
            LinkerTheme(accent, mode) {
                App(state, labels, mode) { m ->
                    mode = m
                    Appearance.setTheme(context, m)
                }
            }
        }
    }
}

private enum class Tab { Home, Lines, Apps, Settings }

@Composable
private fun App(state: AppState, labels: AppLabels, mode: ThemeMode, onMode: (ThemeMode) -> Unit) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var tab by rememberSaveable { mutableStateOf(Tab.Home) }
    // A policy group's page, opened from the Lines tab.
    var openGroup by rememberSaveable { mutableStateOf<String?>(null) }
    // The Lines list's place, kept while a group's page shows (V2EX #214).
    val linesList = rememberLazyListState()
    val denied = stringResource(R.string.vpn_permission_denied)
    val autoName = stringResource(R.string.lines_auto_name)
    val autoAdded = stringResource(R.string.lines_auto_added)
    val onboarding = remember { Onboarding(context.applicationContext) }
    // Home's welcome state adds lines with the same dialogs as Settings.
    var adding by remember { mutableStateOf<AddLines?>(null) }
    AddLinesDialogs(state, adding) { adding = it }

    LaunchedEffect(Unit) { state.poll() }
    // The widget and the Connect/Disconnect shortcut follow what Home shows.
    LaunchedEffect(state.status?.let { WidgetState.of(it) }) {
        state.status?.let { s -> withContext(Dispatchers.IO) { WidgetState.save(context.applicationContext, s) } }
    }

    // Android 13+ shows the VPN's notification (status, Disconnect) only
    // with this permission; the VPN works without it.
    val notifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {}
    LaunchedEffect(Unit) {
        if (Build.VERSION.SDK_INT >= 33 &&
            context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            notifications.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    fun connect() = scope.launch { state.act { start() } }

    // The system's VPN dialog, shown the first time (VpnService.prepare).
    val consent = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (it.resultCode == Activity.RESULT_OK) connect() else state.error = denied
    }

    /** Connect, asking for VPN permission the first time. */
    fun turnOn() {
        val ask = VpnService.prepare(context)
        if (ask != null) consent.launch(ask) else connect()
    }

    // A failed action says so in a toast; on Home, a failed start is in the
    // status line instead.
    val error = state.error
    LaunchedEffect(error) {
        if (error != null && !(tab == Tab.Home && state.status?.running != true)) Toasts.fail(error)
    }

    // Back on another tab returns Home, as most Android apps do; on Home it
    // leaves the app (predictive back shows where it goes).
    BackHandler(enabled = tab != Tab.Home && openGroup == null) { tab = Tab.Home }

    val c = linkerColors
    Scaffold(
        containerColor = c.bg,
        bottomBar = {
            // The desktop's sidebar: its grey, the page in use raised in the
            // panel colour, the others muted.
            Column {
                HorizontalDivider(thickness = 1.dp, color = c.line)
                NavigationBar(containerColor = c.sidebar, tonalElevation = 0.dp) {
                    val item = NavigationBarItemDefaults.colors(
                        selectedIconColor = c.fg,
                        selectedTextColor = c.fg,
                        indicatorColor = c.panel,
                        unselectedIconColor = c.muted,
                        unselectedTextColor = c.muted,
                    )
                    for ((t, icon, label) in listOf(
                        Triple(Tab.Home, R.drawable.lc_house, R.string.nav_home),
                        Triple(Tab.Lines, R.drawable.lc_globe, R.string.nav_lines),
                        Triple(Tab.Apps, R.drawable.lc_app_window, R.string.nav_apps),
                        Triple(Tab.Settings, R.drawable.lc_settings, R.string.nav_settings),
                    )) {
                        NavigationBarItem(
                            selected = tab == t,
                            onClick = {
                                // Tapping Lines again leaves a group's page.
                                if (tab == t && t == Tab.Lines) openGroup = null
                                tab = t
                            },
                            icon = { Icon(painterResource(icon), contentDescription = null, modifier = Modifier.size(22.dp)) },
                            label = { Text(stringResource(label)) },
                            colors = item,
                        )
                    }
                }
            }
        },
    ) { padding ->
        Box(Modifier.padding(padding).fillMaxSize()) {
            // Tabs fade through, as Material's bottom navigation does
            // (instant when the system's animations are off).
            androidx.compose.animation.Crossfade(tab, animationSpec = androidx.compose.animation.core.tween(150), label = "tab") { shownTab ->
                when (shownTab) {
                    Tab.Home -> if (Onboarding.shows(onboarding.state, state.status?.nodes)) {
                        OnboardingScreen(state, onboarding, onTurnOn = { turnOn() }, onPickLine = { tab = Tab.Lines })
                    } else HomeScreen(
                        status = state.status,
                        traffic = state.traffic,
                        delays = state.delays,
                        regions = state.regions,
                        busy = state.busy,
                        error = state.error,
                        onToggle = {
                            if (state.status?.running == true) {
                                scope.launch { state.act { stop() } }
                            } else {
                                turnOn()
                            }
                        },
                        onMode = { m -> scope.launch { state.act { setMode(m) } } },
                        onChangeLine = { tab = Tab.Lines },
                        onAddLines = { adding = it },
                        testing = state.testing,
                        onTest = {
                            val st = state.status
                            val groups = st?.groups?.map { it.name }?.toSet().orEmpty()
                            val names = st?.mainGroup?.members?.filter { it !in groups && it != "DIRECT" && it != "REJECT" }.orEmpty()
                            scope.launch { state.test(names) }
                        },
                    )
                    Tab.Lines -> {
                        val open = openGroup
                        if (open != null) GroupScreen(
                            name = open,
                            status = state.status,
                            delays = state.delays,
                            nodeKinds = state.nodeKinds,
                            testing = state.testing,
                            busy = state.busy,
                            onBack = { openGroup = null },
                            onSelect = { g, m -> scope.launch { state.act { select(g, m) } } },
                            onTest = { g -> scope.launch { state.testGroup(g) } },
                        ) else LinesScreen(
                            status = state.status,
                            delays = state.delays,
                            regions = state.regions,
                            sources = state.sources,
                            testing = state.testing,
                            busy = state.busy,
                            onSelect = { g, m -> scope.launch { state.act { select(g, m) } } },
                            onTest = { names -> scope.launch { state.test(names) } },
                            onAddAuto = {
                                scope.launch {
                                    var said = autoAdded
                                    state.act {
                                        val ch = addAutoGroup(autoName)
                                        // The main group was made automatic: it is back, on the new group.
                                        val args = ch.optJSONObject("summary_args")
                                        if (ch.optString("summary_code") == "group.main_auto" && args != null) {
                                            said = context.getString(R.string.chg_group_main_auto, args.optString("group"), args.optString("name"))
                                        }
                                    }
                                    if (state.error == null) Toasts.ok(said)
                                }
                            },
                            onOpenGroup = { openGroup = it },
                            list = linesList,
                        )
                    }
                    Tab.Apps -> AppsScreen(state, labels)
                    Tab.Settings -> SettingsScreen(state, labels, mode = mode, onMode = onMode, onOpenGuide = {
                        onboarding.set("active")
                        tab = Tab.Home
                    })
                }
            }
            // Action results, above the bottom bar (ui-standard: Toasts).
            ToastHost(Modifier.align(Alignment.BottomCenter))
        }
    }
}
