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
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Settings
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
import androidx.compose.ui.res.stringResource
import dev.linker.android.ui.HomeScreen
import dev.linker.android.ui.GroupScreen
import dev.linker.android.ui.LinesScreen
import dev.linker.android.ui.OnboardingScreen
import dev.linker.android.ui.RequestsScreen
import dev.linker.android.ui.SettingsScreen
import dev.linker.android.ui.LinkerTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * The app: Home, Lines, Requests and Settings in a bottom bar
 * (docs/android-plan.md §5).
 */
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val state = AppState((application as LinkerApplication).manager)
        val labels = AppLabels(this)
        setContent { LinkerTheme { App(state, labels) } }
    }
}

private enum class Tab { Home, Lines, Requests, Settings }

@Composable
private fun App(state: AppState, labels: AppLabels) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var tab by rememberSaveable { mutableStateOf(Tab.Home) }
    // A policy group's page, opened from the Lines tab.
    var openGroup by rememberSaveable { mutableStateOf<String?>(null) }
    val denied = stringResource(R.string.vpn_permission_denied)
    val onboarding = remember { Onboarding(context.applicationContext) }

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

    Scaffold(
        bottomBar = {
            NavigationBar {
                NavigationBarItem(
                    selected = tab == Tab.Home, onClick = { tab = Tab.Home },
                    icon = { Icon(Icons.Filled.Home, contentDescription = null) },
                    label = { Text(stringResource(R.string.nav_home)) },
                )
                NavigationBarItem(
                    selected = tab == Tab.Lines, onClick = { tab = Tab.Lines },
                    icon = { Icon(Icons.Filled.Menu, contentDescription = null) },
                    label = { Text(stringResource(R.string.nav_lines)) },
                )
                NavigationBarItem(
                    selected = tab == Tab.Requests, onClick = { tab = Tab.Requests },
                    icon = { Icon(Icons.AutoMirrored.Filled.List, contentDescription = null) },
                    label = { Text(stringResource(R.string.nav_requests)) },
                )
                NavigationBarItem(
                    selected = tab == Tab.Settings, onClick = { tab = Tab.Settings },
                    icon = { Icon(Icons.Filled.Settings, contentDescription = null) },
                    label = { Text(stringResource(R.string.nav_settings)) },
                )
            }
        },
    ) { padding ->
        Box(Modifier.padding(padding).fillMaxSize()) {
            when (tab) {
                Tab.Home -> if (Onboarding.shows(onboarding.state, state.status?.nodes)) {
                    OnboardingScreen(state, onboarding, onTurnOn = { turnOn() }, onPickLine = { tab = Tab.Lines })
                } else HomeScreen(
                    status = state.status,
                    traffic = state.traffic,
                    delays = state.delays,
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
                        onOpenGroup = { openGroup = it },
                    )
                }
                Tab.Requests -> RequestsScreen(state, labels)
                Tab.Settings -> SettingsScreen(state, labels, onOpenGuide = {
                    onboarding.set("active")
                    tab = Tab.Home
                })
            }
        }
    }
}
