package dev.linker.android.ui

import android.content.ClipboardManager
import android.content.Context
import android.widget.Toast
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import dev.linker.android.AppState
import dev.linker.android.R
import dev.linker.android.looksLikeSubscription
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

// Adding lines, from Settings and from the first-run guide: a subscription
// address, or pasted share links and configs (the desktop's import dialog).

/** Which way of adding lines is open. */
sealed interface AddLines {
    data class Sub(val url: String = "") : AddLines
    data object Paste : AddLines
}

/** The open dialog, if any; adding a subscription or lines says how it went. */
@Composable
fun AddLinesDialogs(state: AppState, open: AddLines?, onOpen: (AddLines?) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    when (open) {
        is AddLines.Sub -> AddSubscriptionDialog(open.url, onDismiss = { onOpen(null) }) { name, url ->
            onOpen(null)
            addSubscription(context, scope, state, name, url)
        }
        AddLines.Paste -> PasteDialog(
            onDismiss = { onOpen(null) },
            onAsSubscription = { url -> onOpen(AddLines.Sub(url)) },
        ) { text ->
            onOpen(null)
            importLines(context, scope, state, text)
        }
        null -> {}
    }
}

private fun addSubscription(context: Context, scope: CoroutineScope, state: AppState, name: String, url: String) {
    scope.launch {
        // Its lines join the main group (a new profile's "Proxy").
        val group = state.status?.mainGroup?.name ?: "Proxy"
        if (state.run { addSubscription(name, url, group) } != null) {
            Toast.makeText(context, context.getString(R.string.sub_added, name), Toast.LENGTH_SHORT).show()
        }
    }
}

private fun importLines(context: Context, scope: CoroutineScope, state: AppState, text: String) {
    scope.launch {
        state.run { importNodes(text) }?.let { n ->
            Toast.makeText(context, context.resources.getQuantityString(R.plurals.imp_done, n, n), Toast.LENGTH_SHORT).show()
        }
    }
}

/** The clipboard's text, or "" (Android shows that Linker read it). */
fun clipboardText(context: Context): String {
    val clip = context.getSystemService(ClipboardManager::class.java)?.primaryClip
    return clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty().trim()
}

/**
 * "Add what you copied": a subscription address opens the subscription
 * dialog with it (it needs a name); anything else is imported as lines.
 */
fun addFromClipboard(context: Context, scope: CoroutineScope, state: AppState, onOpen: (AddLines?) -> Unit) {
    val text = clipboardText(context)
    when {
        text.isEmpty() -> Toast.makeText(context, context.getString(R.string.onb_clip_empty), Toast.LENGTH_SHORT).show()
        looksLikeSubscription(text) -> onOpen(AddLines.Sub(text))
        else -> importLines(context, scope, state, text)
    }
}

@Composable
private fun AddSubscriptionDialog(url0: String, onDismiss: () -> Unit, onAdd: (String, String) -> Unit) {
    var name by remember { mutableStateOf("") }
    var url by remember { mutableStateOf(url0) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(stringResource(R.string.sub_add_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(name, { name = it }, label = { Text(stringResource(R.string.sub_name)) },
                    placeholder = { Text(stringResource(R.string.sub_name_placeholder)) }, singleLine = true)
                // The address is a secret: never logged, masked by the daemon afterwards.
                OutlinedTextField(url, { url = it }, label = { Text(stringResource(R.string.sub_url)) }, singleLine = true)
            }
        },
        confirmButton = {
            TextButton(onClick = { onAdd(name.trim(), url.trim()) }, enabled = name.isNotBlank() && looksLikeSubscription(url)) {
                Text(stringResource(R.string.sub_add_update))
            }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}

@Composable
private fun PasteDialog(onDismiss: () -> Unit, onAsSubscription: (String) -> Unit, onImport: (String) -> Unit) {
    val context = LocalContext.current
    // Start from the clipboard when it holds text, as people usually copy first.
    var text by remember { mutableStateOf(clipboardText(context)) }
    val isSub = looksLikeSubscription(text)
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(stringResource(R.string.imp_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(R.string.imp_body), style = MaterialTheme.typography.bodySmall)
                OutlinedTextField(text, { text = it }, modifier = Modifier.fillMaxWidth().heightIn(min = 120.dp))
                if (isSub) {
                    Text(stringResource(R.string.imp_looks_like_sub), style = MaterialTheme.typography.titleSmall)
                    Text(stringResource(R.string.imp_looks_like_sub_hint), style = MaterialTheme.typography.bodySmall)
                }
            }
        },
        confirmButton = {
            if (isSub) {
                TextButton(onClick = { onAsSubscription(text.trim()) }) { Text(stringResource(R.string.imp_add_as_sub)) }
            } else {
                TextButton(onClick = { onImport(text) }, enabled = text.isNotBlank()) { Text(stringResource(R.string.imp_import)) }
            }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}
