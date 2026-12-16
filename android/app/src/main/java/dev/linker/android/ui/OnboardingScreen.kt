package dev.linker.android.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.linker.android.AppState
import dev.linker.android.Onboarding
import dev.linker.android.R
import dev.linker.android.Status

/**
 * The first-run guide on Home, as the desktop's (web/src/components/
 * Onboarding.tsx) and the iOS app's (#83): add lines, pick a line and turn
 * on, done. On a phone the core running is the VPN, so step 2 picks a line
 * without a speed test; the Lines page tests once Linker is on.
 */
@Composable
fun OnboardingScreen(
    state: AppState,
    onboarding: Onboarding,
    onTurnOn: () -> Unit,
    onPickLine: () -> Unit,
) {
    val status = state.status
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var adding by remember { mutableStateOf<AddLines?>(null) }
    val step = Onboarding.step(status?.nodes ?: 0, status?.running == true)
    LaunchedEffect(Unit) { if (onboarding.state.isEmpty()) onboarding.set("active") }
    // Step 2 shows the line Linker chose: with lines but none chosen yet
    // (a new profile's main group is on DIRECT), choose Auto, else the first.
    val pick = status?.let { firstPick(it) }
    LaunchedEffect(step, pick) {
        val g = status?.mainGroup
        if (step == 2 && g != null && pick != null) state.act { select(g.name, pick) }
    }

    Column(
        Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 16.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(stringResource(R.string.onb_title), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            TextButton(onClick = { onboarding.set("skipped") }) { Text(stringResource(R.string.onb_skip)) }
        }
        StepsRow(step)
        when (step) {
            1 -> {
                Text(stringResource(R.string.onb_import_body), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                GuideCard(Icons.Filled.Add, stringResource(R.string.add_subscription), stringResource(R.string.onb_sub_body), stringResource(R.string.onb_recommended), enabled = !state.busy) {
                    adding = AddLines.Sub()
                }
                GuideCard(Icons.Filled.Edit, stringResource(R.string.onb_paste), stringResource(R.string.onb_paste_body), enabled = !state.busy) {
                    adding = AddLines.Paste
                }
                GuideCard(Icons.AutoMirrored.Filled.List, stringResource(R.string.onb_clip_title), stringResource(R.string.onb_clip_body), enabled = !state.busy) {
                    addFromClipboard(context, scope, state) { adding = it }
                }
            }
            2 -> {
                Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer), modifier = Modifier.fillMaxWidth().clickable(onClick = onPickLine)) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(stringResource(R.string.onb_chosen), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Text(chosenLine(status), style = MaterialTheme.typography.titleMedium)
                        Text(stringResource(R.string.onb_pick_other), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                    }
                }
                Button(onClick = onTurnOn, enabled = !state.busy, modifier = Modifier.fillMaxWidth().height(52.dp)) {
                    Text(stringResource(R.string.onb_step3))
                }
                Text(stringResource(R.string.onb_vpn_once), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            else -> {
                val tones = LocalTones.current
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Icon(Icons.Filled.CheckCircle, contentDescription = null, tint = tones.good)
                    Text(stringResource(R.string.onb_turned_on), style = MaterialTheme.typography.titleMedium, color = tones.good)
                }
                Text("${stringResource(R.string.lines_current)}: ${chosenLine(status)}", style = MaterialTheme.typography.bodyLarge)
                Button(onClick = { onboarding.set("done") }, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.onb_finish)) }
            }
        }
        state.error?.let { Text(stringResource(R.string.start_failed, it), color = MaterialTheme.colorScheme.error) }
    }
    AddLinesDialogs(state, adding) { adding = it }
}

/** The line to choose when the main group has lines but is on DIRECT or nothing: Auto, else the first line. */
internal fun firstPick(s: Status): String? {
    val g = s.mainGroup ?: return null
    if (g.selected.isNotEmpty() && g.selected != "DIRECT" && g.selected != "REJECT") return null
    return s.autoMember ?: g.members.firstOrNull { it != "DIRECT" && it != "REJECT" }
}

/** The line in use: "Automatic (fastest)" for the auto group, else its name. */
@Composable
private fun chosenLine(status: Status?): String {
    val g = status?.mainGroup ?: return stringResource(R.string.home_no_line)
    val pick = g.now?.takeIf { status.running } ?: g.selected
    return when {
        g.selected == status.autoMember && !status.running -> stringResource(R.string.home_auto)
        pick.isEmpty() -> stringResource(R.string.home_no_line)
        else -> status.label(pick)
    }
}

/** "1 Add lines  2 Pick a line  3 Turn on", the current step in colour, past ones ticked. */
@Composable
private fun StepsRow(current: Int) {
    val words = listOf(R.string.onb_step1, R.string.onb_step2, R.string.onb_step3).map { stringResource(it) }
    Row(
        // One element for screen readers ("2 / 3: Pick a line"), not three
        // labels that read like buttons.
        Modifier.fillMaxWidth().clearAndSetSemantics { contentDescription = "$current / 3: ${words[current - 1]}" },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        words.forEachIndexed { i, word ->
            val n = i + 1
            val on = n == current
            val past = n < current
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(
                    Modifier.size(22.dp).background(
                        if (on || past) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surfaceContainerHighest,
                        CircleShape,
                    ),
                    contentAlignment = Alignment.Center,
                ) {
                    if (past) {
                        Icon(Icons.Filled.Check, contentDescription = null, tint = MaterialTheme.colorScheme.onPrimary, modifier = Modifier.size(14.dp))
                    } else {
                        Text(
                            n.toString(),
                            style = MaterialTheme.typography.labelSmall,
                            color = if (on) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
                Text(
                    word,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal,
                    color = if (on) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/** One way to add lines: icon, title (with a badge), a line of explanation. */
@Composable
private fun GuideCard(icon: ImageVector, title: String, detail: String, badge: String? = null, enabled: Boolean, onClick: () -> Unit) {
    Card(
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer),
        modifier = Modifier.fillMaxWidth().clickable(enabled = enabled, onClick = onClick),
    ) {
        Row(Modifier.padding(16.dp), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(title, style = MaterialTheme.typography.titleSmall)
                    badge?.let {
                        Text(
                            it,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.primary,
                            modifier = Modifier.background(MaterialTheme.colorScheme.primary.copy(alpha = 0.12f), RoundedCornerShape(4.dp)).padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                }
                Text(detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}
