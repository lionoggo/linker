package dev.linker.android.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.ButtonDefaults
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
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

    val c = linkerColors
    Column(
        Modifier.verticalScroll(rememberScrollState()).padding(horizontal = PageGutter).padding(top = 8.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Row(Modifier.padding(start = 4.dp, top = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                stringResource(R.string.onb_title),
                style = MaterialTheme.typography.headlineSmall,
                modifier = Modifier.weight(1f).semantics { heading() },
            )
            TextButton(onClick = { onboarding.set("skipped") }, colors = ButtonDefaults.textButtonColors(contentColor = c.muted)) {
                Text(stringResource(R.string.onb_skip), style = MaterialTheme.typography.labelLarge)
            }
        }
        StepsRow(step)
        when (step) {
            1 -> {
                Text(stringResource(R.string.onb_import_body), style = MaterialTheme.typography.bodyMedium, color = c.muted, modifier = Modifier.padding(horizontal = 4.dp))
                GuideCard(R.drawable.lc_rss, stringResource(R.string.add_subscription), stringResource(R.string.onb_sub_body), stringResource(R.string.onb_recommended), enabled = !state.busy) {
                    adding = AddLines.Sub()
                }
                GuideCard(R.drawable.lc_scan_line, stringResource(R.string.scan_qr), stringResource(R.string.scan_hint), enabled = !state.busy) {
                    adding = AddLines.Scan
                }
                GuideCard(R.drawable.lc_clipboard_paste, stringResource(R.string.onb_paste), stringResource(R.string.onb_paste_body), enabled = !state.busy) {
                    adding = AddLines.Paste
                }
                GuideCard(R.drawable.lc_link, stringResource(R.string.onb_clip_title), stringResource(R.string.onb_clip_body), enabled = !state.busy) {
                    addFromClipboard(context, scope, state) { adding = it }
                }
            }
            2 -> {
                LinkerCard(Modifier.fillMaxWidth(), onClick = onPickLine) {
                    Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                        IconBadge(R.drawable.lc_globe)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(stringResource(R.string.onb_chosen), style = MaterialTheme.typography.labelLarge, color = c.muted)
                            Text(chosenLine(status), style = MaterialTheme.typography.titleMedium)
                            Text(stringResource(R.string.onb_pick_other), style = MaterialTheme.typography.bodySmall, color = c.accent2)
                        }
                        Icon(painterResource(R.drawable.lc_chevron_right), contentDescription = null, tint = c.soft, modifier = Modifier.size(18.dp))
                    }
                }
                PrimaryButton(stringResource(R.string.onb_step3), onTurnOn, Modifier.fillMaxWidth(), enabled = !state.busy, busy = state.busy, icon = R.drawable.lc_power, large = true)
                Text(stringResource(R.string.onb_vpn_once), style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(horizontal = 4.dp))
            }
            else -> {
                LinkerCard(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            Icon(painterResource(R.drawable.lc_circle_check), contentDescription = null, tint = c.good, modifier = Modifier.size(22.dp))
                            Text(stringResource(R.string.onb_turned_on), style = MaterialTheme.typography.titleMedium)
                        }
                        Text("${stringResource(R.string.lines_current)}: ${chosenLine(status)}", style = MaterialTheme.typography.bodyMedium, color = c.muted)
                    }
                }
                PrimaryButton(stringResource(R.string.onb_finish), { onboarding.set("done") }, Modifier.fillMaxWidth(), large = true)
            }
        }
        state.error?.let { ErrorNote(stringResource(R.string.start_failed, it)) }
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
                val c = linkerColors
                Box(
                    Modifier.size(22.dp).background(if (on || past) c.accent else c.wash(0.08f), CircleShape),
                    contentAlignment = Alignment.Center,
                ) {
                    if (past) {
                        Icon(painterResource(R.drawable.lc_check), contentDescription = null, tint = c.onAccent, modifier = Modifier.size(13.dp))
                    } else {
                        Text(
                            n.toString(),
                            style = MaterialTheme.typography.labelSmall,
                            color = if (on) c.onAccent else c.muted,
                        )
                    }
                }
                Text(
                    word,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal,
                    color = if (on) c.fg else c.muted,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/** One way to add lines: icon, title (with a badge), a line of explanation. */
@Composable
private fun GuideCard(icon: Int, title: String, detail: String, badge: String? = null, enabled: Boolean, onClick: () -> Unit) {
    val c = linkerColors
    LinkerCard(Modifier.fillMaxWidth(), onClick = onClick, enabled = enabled) {
        Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            IconBadge(icon)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(title, style = MaterialTheme.typography.titleSmall)
                    badge?.let { Tag(it, c.accentInk) }
                }
                Text(detail, style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
        }
    }
}
