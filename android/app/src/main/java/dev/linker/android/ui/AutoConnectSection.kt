package dev.linker.android.ui

import android.content.Intent
import android.provider.Settings
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import dev.linker.android.AppState
import dev.linker.android.LinkerVpnService
import dev.linker.android.R
import dev.linker.android.VpnState
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Connecting without opening Linker: "Connect at startup" (BootReceiver)
 * and Android's Always-on VPN, which only the system's VPN settings turn
 * on. While the VPN runs, says whether Always-on and lockdown ("Block
 * connections without VPN") are on.
 */
@Composable
fun AutoConnectSection(state: AppState) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var startOnBoot by remember { mutableStateOf(VpnState.startOnBoot(context)) }
    var system by remember { mutableStateOf<VpnState.System?>(null) }
    val running = state.status?.running == true

    // Only the VPN service can ask how the system runs it, and the person
    // may have changed that in the system's settings: ask each time this
    // page shows, then read what the service wrote.
    LifecycleResumeEffect(running) {
        val job = scope.launch {
            if (running) {
                runCatching {
                    context.startService(Intent(context, LinkerVpnService::class.java).setAction(LinkerVpnService.ACTION_STATE))
                }
                delay(500)
            }
            system = if (running) VpnState.system(context) else null
        }
        onPauseOrDispose { job.cancel() }
    }

    Column {
        SwitchRow(
            stringResource(R.string.auto_start),
            stringResource(R.string.auto_start_hint),
            startOnBoot,
            onChange = {
                startOnBoot = it
                VpnState.setStartOnBoot(context, it)
            },
        )
        RowDivider()
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(stringResource(R.string.always_on_title), style = MaterialTheme.typography.bodyLarge)
            Text(stringResource(R.string.always_on_body), style = MaterialTheme.typography.bodySmall, color = linkerColors.muted)
            system?.let { s ->
                val (text, tone) = when {
                    s.lockdown -> R.string.always_on_lockdown to linkerColors.good
                    s.alwaysOn -> R.string.always_on_on to linkerColors.good
                    else -> R.string.always_on_off to linkerColors.muted
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Box(Modifier.size(8.dp).background(tone, CircleShape))
                    Text(stringResource(text), style = MaterialTheme.typography.bodyMedium)
                }
            }
            Spacer(Modifier.size(4.dp))
            GhostButton(stringResource(R.string.open_vpn_settings), {
                runCatching { context.startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) }
            })
        }
    }
}
