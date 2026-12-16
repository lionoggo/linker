package dev.linker.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import dev.linker.android.ui.firstPick

class OnboardingTest {
    @Test
    fun shows() {
        // Never seen, no lines: shown.
        assertTrue(Onboarding.shows("", 0))
        // Never seen, but lines already: not unasked; nor before the status is known.
        assertFalse(Onboarding.shows("", 3))
        assertFalse(Onboarding.shows("", null))
        // Reopened from Settings: shown whatever the lines.
        assertTrue(Onboarding.shows("active", 3))
        assertFalse(Onboarding.shows("done", 0))
        assertFalse(Onboarding.shows("skipped", 0))
    }

    @Test
    fun steps() {
        assertEquals(1, Onboarding.step(0, false))
        assertEquals(2, Onboarding.step(4, false))
        assertEquals(3, Onboarding.step(4, true))
    }

    @Test
    fun choosesALineWhenNoneIs() {
        fun status(selected: String, members: List<String>, auto: Boolean) = Status(
            running = false, mode = "rule", nodes = 2,
            groups = listOfNotNull(
                Group("Proxy", "select", members, selected, null),
                if (auto) Group("Auto", "url-test", listOf("HK", "JP"), "HK", null) else null,
            ),
            nicknames = emptyMap(), lastError = null,
        )
        // A new profile: on DIRECT. Auto when there is one, else the first line.
        assertEquals("Auto", firstPick(status("DIRECT", listOf("DIRECT", "Auto", "HK", "JP"), auto = true)))
        assertEquals("HK", firstPick(status("DIRECT", listOf("DIRECT", "HK", "JP"), auto = false)))
        assertEquals("HK", firstPick(status("", listOf("HK", "JP"), auto = false)))
        // A line is chosen already: leave it.
        assertNull(firstPick(status("JP", listOf("DIRECT", "HK", "JP"), auto = false)))
    }
}
