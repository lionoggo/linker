package dev.linker.android

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Bundle
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

/**
 * The launcher's shortcuts (long-press Linker's icon): connect or
 * disconnect, switch the mode. No screen of its own: it runs the action
 * and closes, or opens the app when connecting needs the VPN dialog.
 */
class ShortcutActivity : Activity() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val action = intent?.getStringExtra(EXTRA_DO)
        if (action == null) {
            finish()
            return
        }
        scope.launch {
            if (!QuickActions.run(this@ShortcutActivity, action)) {
                startActivity(Intent(this@ShortcutActivity, MainActivity::class.java))
            }
            finish()
        }
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    companion object {
        const val ACTION = "dev.linker.android.SHORTCUT"
        const val EXTRA_DO = "do"

        fun intent(context: Context, action: String): Intent =
            Intent(context, ShortcutActivity::class.java).setAction(ACTION).putExtra(EXTRA_DO, action)
    }
}
