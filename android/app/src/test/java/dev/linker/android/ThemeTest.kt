package dev.linker.android

import androidx.compose.ui.graphics.Color
import dev.linker.android.ui.Accent
import dev.linker.android.ui.LinkerColors
import org.junit.Assert.assertEquals
import org.junit.Test
import java.io.File

/**
 * The phone's colours are the desktop's: every token and accent in
 * ui/Theme.kt matches web/src/index.css, so a change there fails here
 * until the app follows (docs/appearance.md).
 */
class ThemeTest {
    private val css: String = listOf("../../web/src/index.css", "../web/src/index.css", "web/src/index.css")
        .map { File(it) }.first { it.exists() }.readText()

    /** "--name: 1 2 3;" in a CSS block, as a colour. */
    private fun tokens(block: String): Map<String, Color> =
        Regex("--([a-z0-9-]+):\\s*(\\d+) (\\d+) (\\d+);").findAll(block)
            .associate { m -> m.groupValues[1] to Color(m.groupValues[2].toInt(), m.groupValues[3].toInt(), m.groupValues[4].toInt()) }

    private fun block(start: String): String {
        val i = css.indexOf(start)
        check(i >= 0) { "index.css: no $start" }
        return css.substring(i, css.indexOf('}', i))
    }

    private fun check(c: LinkerColors, t: Map<String, Color>) {
        assertEquals("bg", t["bg"], c.bg)
        assertEquals("panel", t["panel"], c.panel)
        assertEquals("sidebar", t["sidebar"], c.sidebar)
        assertEquals("line", t["line"], c.line)
        assertEquals("fg", t["fg"], c.fg)
        assertEquals("muted", t["muted"], c.muted)
        assertEquals("soft", t["soft"], c.soft)
        assertEquals("good", t["good"], c.good)
        assertEquals("warn", t["warn"], c.warn)
        assertEquals("bad", t["bad"], c.bad)
        assertEquals("accent", t["accent"], c.accent)
        assertEquals("accent2", t["accent2"], c.accent2)
    }

    @Test
    fun lightAndDarkTokens() {
        check(LinkerColors.of(false, Accent.Mist), tokens(block(":root {")))
        check(LinkerColors.of(true, Accent.Mist), tokens(block(":root[data-theme=\"dark\"] {")))
    }

    @Test
    fun accents() {
        // Mist is the default, the :root tokens above.
        for (a in Accent.entries.filter { it != Accent.Mono && it != Accent.Mist }) {
            val light = tokens(block(":root[data-accent=\"${a.id}\"]"))
            val dark = tokens(block(":root[data-theme=\"dark\"][data-accent=\"${a.id}\"]"))
            assertEquals("${a.id} light", light["accent"], a.light)
            assertEquals("${a.id} light 2", light["accent2"], a.light2)
            assertEquals("${a.id} dark", dark["accent"], a.dark)
            assertEquals("${a.id} dark 2", dark["accent2"], a.dark2)
        }
        // Mono is the text colour; the ink on a tint is accent2 in light mode, the accent in dark mode.
        assertEquals(LinkerColors.of(false, Accent.Mono).fg, Accent.Mono.light)
        assertEquals(LinkerColors.of(true, Accent.Mono).fg, Accent.Mono.dark)
        assertEquals(Accent.Sage.light2, LinkerColors.of(false, Accent.Sage).accentInk)
        assertEquals(Accent.Sage.dark, LinkerColors.of(true, Accent.Sage).accentInk)
    }

    @Test
    fun unknownAccentIsMist() {
        assertEquals(Accent.Mist, Accent.of(null))
        assertEquals(Accent.Mist, Accent.of("teal"))
        assertEquals(Accent.Clay, Accent.of("clay"))
    }
}
