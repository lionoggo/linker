package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Test

class AppsTest {
    @Test
    fun parse() {
        val o = JSONObject("""{"apps":[{"name":"org.telegram.messenger","match":"org.telegram.messenger","route":"US","via":"Tokyo"},{"name":"com.x","route":""}]}""")
        assertEquals(listOf(SeenApp("org.telegram.messenger", "US", "Tokyo"), SeenApp("com.x", "follow", null)), parseApps(o))
    }

    @Test
    fun rowsMergeAndOrder() {
        val seen = listOf(SeenApp("com.android.shell", "follow", "SS"), SeenApp("org.telegram.messenger", "direct", null), SeenApp("dev.linker.android", "follow", null))
        val installed = listOf("com.android.chrome" to "Chrome", "org.telegram.messenger" to "Telegram", "com.b" to "Bank")
        val rows = appRows(seen, installed, { null }, self = "dev.linker.android")
        // Own choice first, then seen online, then by name; Linker itself is left out.
        assertEquals(listOf("org.telegram.messenger", "com.android.shell", "com.b", "com.android.chrome"), rows.map { it.pkg })
        assertEquals("com.android.shell", rows[1].label)
        assertEquals("SS", rows[1].via)
        assertEquals(listOf("com.android.chrome"), searchApps(rows, "chro").map { it.pkg })
        assertEquals(listOf("org.telegram.messenger"), searchApps(rows, "TELEGRAM").map { it.pkg })
    }

    @Test
    fun kinds() {
        assertEquals(RouteKind.Follow, routeKind("follow"))
        assertEquals(RouteKind.Follow, routeKind("proxy"))
        assertEquals(RouteKind.Fastest, routeKind("auto"))
        assertEquals(RouteKind.Direct, routeKind("direct"))
        assertEquals(RouteKind.Country("US"), routeKind("US"))
        assertEquals(RouteKind.Line("Tokyo 01"), routeKind("node:Tokyo 01"))
        assertEquals(RouteKind.Custom, routeKind("custom"))
    }
}
