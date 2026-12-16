package dev.linker.android

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

/**
 * The first-run guide's state, as the desktop's localStorage key and the
 * iOS app's UserDefaults key (linker.onboarding): "" before it ever showed,
 * "active" while it runs (or after Settings reopens it), "done" or
 * "skipped" afterwards. Only the app process reads it.
 */
class Onboarding(context: Context) {
    private val prefs = context.getSharedPreferences("linker", Context.MODE_PRIVATE)

    var state by mutableStateOf(prefs.getString(KEY, "") ?: "")
        private set

    fun set(s: String) {
        state = s
        prefs.edit().putString(KEY, s).apply()
    }

    companion object {
        private const val KEY = "onboarding"

        /**
         * Shown while it runs, or to someone with no lines who never saw it.
         * People who already have lines never see it unasked.
         */
        fun shows(state: String, nodes: Int?): Boolean = state == "active" || (state.isEmpty() && nodes == 0)

        /** 1 add lines, 2 pick a line and turn on, 3 on. */
        fun step(nodes: Int, running: Boolean): Int = when {
            nodes == 0 -> 1
            !running -> 2
            else -> 3
        }
    }
}
