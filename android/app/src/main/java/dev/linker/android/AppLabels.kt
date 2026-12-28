package dev.linker.android

import android.content.Context
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import java.util.concurrent.ConcurrentHashMap

/** An app the per-app picker offers. [system]: no launcher entry (a service, a system component). */
data class PickApp(val pkg: String, val label: String, val system: Boolean)

/**
 * Names and icons of the apps behind connections, by package. Only apps
 * Linker may see are found (the GitHub APKs see every app; a Play build only
 * those with a launcher entry); the others show their package name.
 */
class AppLabels(context: Context) {
    private val pm = context.packageManager
    private val labels = ConcurrentHashMap<String, String>()
    private val icons = ConcurrentHashMap<String, ImageBitmap>()
    private val missing = ConcurrentHashMap.newKeySet<String>()

    fun label(pkg: String): String? {
        labels[pkg]?.let { return it }
        if (pkg in missing) return null
        return try {
            pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString().also { labels[pkg] = it }
        } catch (_: PackageManager.NameNotFoundException) {
            missing.add(pkg)
            null
        }
    }

    /** Apps people open (a launcher entry), but Linker: what the per-app list offers. */
    fun launchable(self: String): List<Pair<String, String>> {
        val intent = android.content.Intent(android.content.Intent.ACTION_MAIN).addCategory(android.content.Intent.CATEGORY_LAUNCHER)
        return pm.queryIntentActivities(intent, 0)
            .map { it.activityInfo.packageName }
            .distinct()
            .filter { it != self }
            .map { it to (label(it) ?: it) }
            .sortedBy { it.second.lowercase() }
    }

    /**
     * Every app this build can see, but Linker: the launchable ones, then
     * those without a launcher entry (marked [PickApp.system]), each by name.
     * A Play build sees no more than [launchable] here.
     */
    fun installed(self: String): List<PickApp> {
        val open = launchable(self)
        val seen = open.map { it.first }.toSet()
        @Suppress("DEPRECATION")
        val all = if (android.os.Build.VERSION.SDK_INT >= 33) {
            pm.getInstalledApplications(PackageManager.ApplicationInfoFlags.of(0))
        } else {
            pm.getInstalledApplications(0)
        }
        val rest = all.asSequence()
            .map { it.packageName }
            .filter { it != self && it !in seen }
            .distinct()
            .map { PickApp(it, label(it) ?: it, system = true) }
            .sortedBy { it.label.lowercase() }
            .toList()
        return open.map { PickApp(it.first, it.second, system = false) } + rest
    }

    fun icon(pkg: String, sizePx: Int): ImageBitmap? {
        icons[pkg]?.let { return it }
        if (pkg in missing) return null
        return try {
            val d = pm.getApplicationIcon(pkg)
            val b = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888)
            d.setBounds(0, 0, sizePx, sizePx)
            d.draw(Canvas(b))
            b.asImageBitmap().also { icons[pkg] = it }
        } catch (_: PackageManager.NameNotFoundException) {
            missing.add(pkg)
            null
        }
    }
}
