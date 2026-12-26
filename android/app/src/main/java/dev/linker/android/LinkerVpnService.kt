package dev.linker.android

import android.app.Notification
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.util.Log
import androidx.core.app.ServiceCompat
import dev.linker.linkerkit.InterfaceListener
import dev.linker.linkerkit.Linkerkit
import dev.linker.linkerkit.Platform
import dev.linker.linkerkit.Tunnel
import org.json.JSONArray
import org.json.JSONObject
import java.net.InetAddress
import java.net.InetSocketAddress

/**
 * The VPN: runs in its own process (:vpn) with only the core
 * (mobile/linkerkit Tunnel) and its control socket. It starts from the
 * config the daemon saved (tunnel.json), so Always-on VPN can start it
 * without the app.
 */
class LinkerVpnService : VpnService() {
    private var tunnel: Tunnel? = null
    // The VPN interface. Go works on a duplicate of its descriptor; the VPN
    // stays up until this one is closed too.
    private var tunFd: ParcelFileDescriptor? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                stop(forget = true, warnLockdown = true)
                return START_NOT_STICKY
            }
            ACTION_STATE -> {
                // The app asks how the system runs the VPN (Settings).
                if (tunnel != null) saveSystemState() else stopSelf()
            }
            // ACTION_START from the app; or, in the background: the boot
            // receiver, the system starting an Always-on VPN (intent action
            // android.net.VpnService), or a restart (no intent).
            else -> start(background = intent?.action != ACTION_START || intent.getBooleanExtra(EXTRA_BACKGROUND, false))
        }
        return START_STICKY
    }

    private fun start(background: Boolean) {
        Log.i(TAG, "start (running: ${tunnel != null}, background: $background)")
        ServiceCompat.startForeground(this, NOTIFICATION_ID, notification(), foregroundType())
        getSystemService(NotificationManager::class.java).cancel(NOTICE_ID)
        if (tunnel != null) {
            // The app reloads a running VPN; a background start finds it
            // already running (Always-on turned on, or after the boot
            // receiver) and leaves its connections alone.
            if (!background) {
                try {
                    tunnel?.reload()
                } catch (e: Exception) {
                    // A new config that does not start must not crash the
                    // service, which would take the VPN down with it.
                    // Never log the config: it holds node secrets.
                    Log.e(TAG, "reload: ${e.message}")
                    if (tunnel?.running() != true) {
                        // Nothing runs, not even the config before: with
                        // the VPN up, apps would have no internet at all.
                        stop(forget = false, warnLockdown = true)
                        return
                    }
                }
            }
            saveSystemState()
            return
        }
        if (!VpnState.hasConfig(this)) {
            // Always-on VPN before Linker ever connected: nothing to start.
            Log.w(TAG, "start: no config yet")
            notice(R.string.vpn_notice_setup, connect = false)
            stop(forget = false, warnLockdown = false)
            return
        }
        try {
            tunnel = Linkerkit.startTunnel(filesDir.absolutePath, CorePlatform())
            VpnState.setWanted(this, true)
            WidgetState.setRunning(this, true)
            saveSystemState()
        } catch (e: Exception) {
            // Never log the config: it holds node secrets.
            Log.e(TAG, "start: ${e.message}")
            // The app shows its own error; nobody sees one in the background.
            if (background) notice(R.string.vpn_notice_failed, connect = true)
            stop(forget = false, warnLockdown = false)
        }
    }

    /**
     * Stops the VPN. forget: the person turned it off (or another VPN took
     * over), so it does not come back at startup. warnLockdown: with
     * "Block connections without VPN" on, apps now have no internet; say so.
     */
    private fun stop(forget: Boolean, warnLockdown: Boolean) {
        val lockdown = Build.VERSION.SDK_INT >= 29 && isLockdownEnabled
        Log.i(TAG, "stop (lockdown: $lockdown)")
        if (forget) VpnState.setWanted(this, false)
        VpnState.setSystem(this, null)
        try {
            tunnel?.close()
        } catch (e: Exception) {
            Log.e(TAG, "stop: ${e.message}")
        }
        tunnel = null
        closeTun()
        WidgetState.setRunning(this, false)
        stopForeground(STOP_FOREGROUND_REMOVE)
        if (warnLockdown && lockdown) notice(R.string.vpn_notice_lockdown, connect = true)
        stopSelf()
    }

    override fun onRevoke() {
        // Another VPN took over, or the person turned Linker off in Settings.
        stop(forget = true, warnLockdown = false)
    }

    override fun onDestroy() {
        // Not forgetting: the phone shutting down or the system stopping
        // the process is not the person turning the VPN off.
        tunnel?.let { runCatching { it.close() } }
        tunnel = null
        VpnState.setSystem(this, null)
        closeTun()
        super.onDestroy()
    }

    /** Always-on and lockdown, for Settings (Android 10+ can say). */
    private fun saveSystemState() {
        VpnState.setSystem(this, if (Build.VERSION.SDK_INT >= 29) VpnState.System(isAlwaysOn, isLockdownEnabled) else null)
    }

    /** A notice when the VPN is off and the person may not know it. */
    private fun notice(text: Int, connect: Boolean) {
        val open = PendingIntent.getActivity(
            this, 2, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE,
        )
        val b = Notification.Builder(this, LinkerApplication.CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_linker)
            .setContentTitle(getString(R.string.vpn_notice_title))
            .setContentText(getString(text))
            .setStyle(Notification.BigTextStyle().bigText(getString(text)))
            .setContentIntent(open)
            .setAutoCancel(true)
        if (connect) {
            val start = PendingIntent.getForegroundService(
                this, 3,
                Intent(this, LinkerVpnService::class.java).setAction(ACTION_START).putExtra(EXTRA_BACKGROUND, true),
                PendingIntent.FLAG_IMMUTABLE,
            )
            b.addAction(Notification.Action.Builder(null, getString(R.string.connect), start).build())
        }
        getSystemService(NotificationManager::class.java).notify(NOTICE_ID, b.build())
    }

    private fun closeTun() {
        tunFd?.let { runCatching { it.close() } }
        tunFd = null
    }

    private fun foregroundType(): Int =
        if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED else 0

    private fun notification(): Notification {
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE,
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, LinkerVpnService::class.java).setAction(ACTION_STOP), PendingIntent.FLAG_IMMUTABLE,
        )
        return Notification.Builder(this, LinkerApplication.CHANNEL_VPN)
            .setSmallIcon(R.drawable.ic_linker)
            .setContentTitle(getString(R.string.connected))
            .setContentIntent(open)
            .setOngoing(true)
            .addAction(Notification.Action.Builder(null, getString(R.string.disconnect), stop).build())
            .build()
    }

    /**
     * What the core asks of Android (mobile/linkerkit Platform). A separate
     * class: Platform.protect and VpnService.protect differ in return type.
     */
    private inner class CorePlatform : Platform {
        override fun openTun(optionsJSON: String): Int {
            val o = JSONObject(optionsJSON)
            val b = Builder().setSession(getString(R.string.app_name))
            o.optInt("mtu").takeIf { it > 0 }?.let { b.setMtu(it) }
            val has6 = addPrefixes(o.optJSONArray("inet6_address")) { a, n -> b.addAddress(a, n) }
            addPrefixes(o.optJSONArray("inet4_address")) { a, n -> b.addAddress(a, n) }
            if (o.optBoolean("auto_route")) {
                // No routes listed means the default route.
                if (!addPrefixes(o.optJSONArray("inet4_routes")) { a, n -> b.addRoute(a, n) }) b.addRoute("0.0.0.0", 0)
                if (has6 && !addPrefixes(o.optJSONArray("inet6_routes")) { a, n -> b.addRoute(a, n) }) b.addRoute("::", 0)
                if (Build.VERSION.SDK_INT >= 33) {
                    for (key in listOf("inet4_route_excludes", "inet6_route_excludes")) {
                        addPrefixes(o.optJSONArray(key)) { a, n ->
                            b.excludeRoute(android.net.IpPrefix(InetAddress.getByName(a), n))
                        }
                    }
                }
            }
            strings(o.optJSONArray("dns_servers")).forEach { b.addDnsServer(it) }
            // Linker itself is always in its VPN: the core's TCP stack answers
            // through the tun interface, so with Linker outside it no TCP
            // connection would work. Its own outbound sockets still go around
            // the VPN (protect). sing-box's Android client does the same.
            var include = strings(o.optJSONArray("include_packages"))
            if (include.isNotEmpty()) include = (include + packageName).distinct()
            val exclude = strings(o.optJSONArray("exclude_packages")) - packageName
            var included = 0
            for (p in include) {
                try {
                    b.addAllowedApplication(p)
                    included++
                } catch (_: PackageManager.NameNotFoundException) {
                    // Not installed (any more), or not visible to Linker.
                    Log.w(TAG, "per-app VPN: no app $p")
                }
            }
            if (include.isEmpty()) {
                for (p in exclude) {
                    try {
                        b.addDisallowedApplication(p)
                    } catch (_: PackageManager.NameNotFoundException) {
                        Log.w(TAG, "per-app VPN: no app $p")
                    }
                }
            }
            Log.i(TAG, "tun: mtu ${o.optInt("mtu")}, include $included app(s), exclude ${if (include.isEmpty()) exclude.size else 0} app(s)")
            b.setBlocking(false)
            if (Build.VERSION.SDK_INT >= 29) b.setMetered(false)
            val pfd = b.establish() ?: throw IllegalStateException(getString(R.string.vpn_permission_denied))
            // Go dups the descriptor; this one is kept and closed on stop
            // (a reload opens a new interface and replaces it).
            closeTun()
            tunFd = pfd
            return pfd.fd
        }

        override fun protectsSockets(): Boolean = true

        override fun protect(fd: Int) {
            if (!this@LinkerVpnService.protect(fd)) throw IllegalStateException("protect($fd) failed")
        }

        override fun findsConnectionOwners(): Boolean = Build.VERSION.SDK_INT >= 29

        override fun connectionOwnerJSON(ipProtocol: Int, srcAddr: String, srcPort: Int, dstAddr: String, dstPort: Int): String {
            if (Build.VERSION.SDK_INT < 29) throw UnsupportedOperationException("needs Android 10")
            val cm = getSystemService(ConnectivityManager::class.java)
            val uid = cm.getConnectionOwnerUid(
                ipProtocol,
                InetSocketAddress(InetAddress.getByName(srcAddr), srcPort),
                InetSocketAddress(InetAddress.getByName(dstAddr), dstPort),
            )
            if (uid < 0) throw IllegalStateException("no owner")
            val names = packageManager.getPackagesForUid(uid)?.toList() ?: emptyList()
            return JSONObject().put("uid", uid).put("package_names", JSONArray(names)).toString()
        }

        override fun startDefaultInterfaceMonitor(l: InterfaceListener) {
            val cm = getSystemService(ConnectivityManager::class.java)
            val cb = object : ConnectivityManager.NetworkCallback() {
                private var name = ""
                private var metered = false

                override fun onLinkPropertiesChanged(network: Network, lp: LinkProperties) {
                    name = lp.interfaceName ?: ""
                    // The core's "local" DNS server asks these: Go cannot
                    // read Android's resolvers itself.
                    l.updateDNSServers(dnsJSON(lp))
                    l.updateDefaultInterface(name, metered, false)
                }

                override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                    metered = !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)
                    if (name != "") l.updateDefaultInterface(name, metered, false)
                }

                override fun onLost(network: Network) {
                    name = ""
                    l.updateDNSServers("[]")
                    l.updateDefaultInterface("", false, false)
                }
            }
            // The DNS servers at once: the core's first lookups (rule
            // sets) come before the callback below first reports them.
            physicalNetwork(cm)?.let { n ->
                cm.getLinkProperties(n)?.let { lp -> l.updateDNSServers(dnsJSON(lp)) }
            }
            // The best physical network. Not registerDefaultNetworkCallback:
            // this app's own default network is its VPN once it is up.
            val request = NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                .build()
            if (Build.VERSION.SDK_INT >= 31) {
                cm.registerBestMatchingNetworkCallback(request, cb, Handler(Looper.getMainLooper()))
            } else {
                cm.requestNetwork(request, cb)
            }
            networkCallback = cb
        }

        /** A connected physical (not VPN) network with internet, if any. */
        @Suppress("DEPRECATION") // allNetworks: the callback reports later changes
        private fun physicalNetwork(cm: ConnectivityManager): Network? =
            cm.allNetworks.firstOrNull { n ->
                cm.getNetworkCapabilities(n)?.let {
                    it.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) &&
                        it.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                } == true
            }

        private fun dnsJSON(lp: LinkProperties): String = JSONArray(lp.dnsServers.mapNotNull { it.hostAddress }).toString()

        override fun closeDefaultInterfaceMonitor(l: InterfaceListener) {
            networkCallback?.let { getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(it) }
            networkCallback = null
        }

        // Wi-Fi names need location permission on Android: v0.2, opt-in.
        override fun wiFiJSON(): String = ""

        override fun includeAllNetworks(): Boolean = false
    }

    companion object {
        const val ACTION_START = "dev.linker.android.START"
        const val ACTION_STOP = "dev.linker.android.STOP"
        const val ACTION_STATE = "dev.linker.android.STATE"
        /** A start nobody watches (boot, a notice's Connect): failures become a notice. */
        const val EXTRA_BACKGROUND = "background"
        private const val NOTIFICATION_ID = 1
        private const val NOTICE_ID = 2
        private const val TAG = "LinkerVpn"

        /** Calls add with each "address/bits" of a; true if there was any. */
        private fun addPrefixes(a: JSONArray?, add: (String, Int) -> Unit): Boolean {
            val list = strings(a)
            for (p in list) {
                val i = p.lastIndexOf('/')
                add(p.substring(0, i), p.substring(i + 1).toInt())
            }
            return list.isNotEmpty()
        }

        private fun strings(a: JSONArray?): List<String> =
            if (a == null) emptyList() else List(a.length()) { a.getString(it) }
    }
}
