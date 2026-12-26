package dev.linker.android

import android.content.Context
import android.content.Intent
import android.net.VpnService
import androidx.core.content.ContextCompat
import dev.linker.linkerkit.Host

/**
 * What the daemon asks of the app (mobile/linkerkit Host): start and stop
 * the VPN service. The daemon has already written tunnel.json; the service
 * starts the core from it and answers on filesDir/l.sock, which the daemon
 * waits for.
 */
class LinkerHost(private val context: Context) : Host {
    override fun startVPN() {
        // The person allows the VPN in the activity (VpnService.prepare)
        // before asking the daemon to start; from anywhere else, say so.
        if (VpnService.prepare(context) != null) {
            throw IllegalStateException(context.getString(R.string.vpn_permission_denied))
        }
        ContextCompat.startForegroundService(
            context,
            Intent(context, LinkerVpnService::class.java).setAction(LinkerVpnService.ACTION_START),
        )
    }

    override fun stopVPN() {
        context.startService(Intent(context, LinkerVpnService::class.java).setAction(LinkerVpnService.ACTION_STOP))
    }

    // For network policies and SUBNET rules; the Wi-Fi name is not read yet.
    override fun networkJSON(): String = NetworkInfo.snapshotJSON(context)

    // Secrets, encrypted with an Android Keystore key (SecretBox).
    private val secrets by lazy { SecretBox(context) }

    override fun secretGet(name: String): String = secrets.get(name)

    override fun secretSet(name: String, value: String) = secrets.set(name, value)

    override fun secretDelete(name: String) = secrets.delete(name)
}
