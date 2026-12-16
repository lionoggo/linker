package dev.linker.android.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import dev.linker.android.R

// The one-row toolbar of the desktop's filter pages (LNK-65,
// web/src/components/filters.tsx): searching and sorting are occasional,
// so they sit behind icons instead of taking rows of their own.

/**
 * The search icon of a page's title row. The field it opens
 * (SearchField) goes under the row; it stays open while it has text.
 */
@Composable
fun SearchButton(description: String, onClick: () -> Unit) {
    IconButton(onClick = onClick) { Icon(Icons.Filled.Search, contentDescription = description) }
}

/**
 * The search field a SearchButton opened, focused at once. Close clears
 * the search and folds it back into the icon; the keyboard's search key
 * just closes the keyboard (the list filters as people type).
 */
@Composable
fun SearchField(query: String, onQuery: (String) -> Unit, placeholder: String, onClose: () -> Unit, modifier: Modifier = Modifier) {
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
    OutlinedTextField(
        value = query,
        onValueChange = onQuery,
        singleLine = true,
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        keyboardActions = KeyboardActions(onSearch = { focusManager.clearFocus() }),
        placeholder = { Text(placeholder) },
        leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
        trailingIcon = {
            IconButton(onClick = onClose) { Icon(Icons.Filled.Close, contentDescription = stringResource(R.string.clear_search)) }
        },
        modifier = modifier.fillMaxWidth().focusRequester(focus),
    )
}

/** One choice in a FilterMenu: checked when it is the one in use. */
data class MenuChoice(val label: String, val checked: Boolean, val onClick: () -> Unit)

/** A titled set of choices in a FilterMenu ("Sort": default, fastest first). */
data class MenuSection(val title: String?, val choices: List<MenuChoice>)

/**
 * The "Filters" icon: sorting and the less used filters, in a menu. A dot
 * on the icon says a filter (not the sort order) is on, as the desktop's
 * count does.
 */
@Composable
fun FilterMenu(sections: List<MenuSection>, filtered: Boolean) {
    var open by remember { mutableStateOf(false) }
    Box {
        IconButton(onClick = { open = true }) {
            BadgedBox(badge = { if (filtered) Badge(Modifier.size(6.dp)) }) {
                Icon(Icons.Filled.MoreVert, contentDescription = stringResource(R.string.filters))
            }
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            sections.forEachIndexed { i, s ->
                if (i > 0) HorizontalDivider()
                s.title?.let {
                    Text(
                        it,
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                    )
                }
                for (c in s.choices) {
                    DropdownMenuItem(
                        text = { Text(c.label) },
                        leadingIcon = {
                            if (c.checked) Icon(Icons.Filled.Check, contentDescription = null) else Spacer(Modifier.size(24.dp))
                        },
                        onClick = {
                            c.onClick()
                            open = false
                        },
                    )
                }
            }
        }
    }
}
