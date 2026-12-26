package dev.linker.android

import kotlin.math.roundToInt

// What a policy group's page shows, apart from the words: the desktop's
// rules (web/src/pages/Policies.tsx) and the iOS app's (ios/App/Views/
// LinesView.swift). The screens turn these into strings_shared.xml texts.

/** The kinds there are words for (group_*); anything else is manual. */
fun groupKind(type: String): String =
    if (type in listOf("url-test", "fallback", "load-balance", "smart")) type else "select"

/**
 * The member in use, and the exit it leads to through nested groups
 * ("Auto → HK 01"). A load balancer has none: each connection picks.
 */
fun currentText(g: Group): String? {
    if (g.type == "load-balance" || g.selected.isEmpty()) return null
    val now = g.now
    return if (!now.isNullOrEmpty() && now != g.selected) "${g.selected} → $now" else g.selected
}

/** A fallback group that is not on its first member. */
fun onBackup(g: Group): Boolean =
    g.type == "fallback" && g.members.isNotEmpty() && g.selected.isNotEmpty() && g.selected != g.members[0]

/** The members a fallback group skipped: those before the one in use. */
fun skippedMembers(g: Group): List<String> = g.members.takeWhile { it != g.selected }

/** Why a fallback member is down, from the core's English reason. */
sealed interface DownReason {
    data class Check(val err: String) : DownReason
    data class Failures(val n: Int, val err: String) : DownReason
    data object Unknown : DownReason
    /** A reason Linker has no words for: shown as it is. */
    data class Other(val text: String) : DownReason
}

private val checkFailed = Regex("^health check failed: (.*)$", RegexOption.DOT_MATCHES_ALL)
private val failuresInARow = Regex("^(\\d+) connection failures in a row: (.*)$", RegexOption.DOT_MATCHES_ALL)

fun downReason(r: String?): DownReason {
    if (r.isNullOrEmpty()) return DownReason.Unknown
    checkFailed.find(r)?.let { return DownReason.Check(it.groupValues[1]) }
    failuresInARow.find(r)?.let { return DownReason.Failures(it.groupValues[1].toInt(), it.groupValues[2]) }
    return DownReason.Other(r)
}

/** Why a smart group last moved, or made its first choice. */
sealed interface SwitchWhy {
    data object SpeedTest : SwitchWhy
    data object FirstConnect : SwitchWhy
    data object FirstHealth : SwitchWhy
    data object Tested : SwitchWhy
    data object Better : SwitchWhy
    data class DownFailures(val n: Int) : SwitchWhy
    data object DownCheck : SwitchWhy
    data object Down : SwitchWhy
}

private val switchFailures = Regex("is down \\((\\d+) connection failures in a row\\)")

fun switchWhy(sw: GroupSwitch): SwitchWhy {
    if (" was fastest in a speed test" in sw.reason) return SwitchWhy.SpeedTest
    if (sw.from.isEmpty()) return if ("first to connect" in sw.reason) SwitchWhy.FirstConnect else SwitchWhy.FirstHealth
    if ("is not tested yet" in sw.reason) return SwitchWhy.Tested
    if (!sw.failover) return SwitchWhy.Better
    switchFailures.find(sw.reason)?.let { return SwitchWhy.DownFailures(it.groupValues[1].toInt()) }
    if ("is down (health check failed)" in sw.reason) return SwitchWhy.DownCheck
    return SwitchWhy.Down
}

/**
 * A smart member's state, by the desktop's rules (#77): why it is down;
 * "just started" when there are too few results for a rate; else the
 * success rate as it is.
 */
sealed interface ScoreState {
    data class DownFailures(val n: Int) : ScoreState
    data object DownCheck : ScoreState
    data object Down : ScoreState
    data object Few : ScoreState
    data class Rate(val percent: Int) : ScoreState
}

fun scoreState(sc: MemberScore): ScoreState = when {
    sc.down && sc.downReason == "failures" -> ScoreState.DownFailures(sc.failures)
    sc.down && sc.downReason == "check" -> ScoreState.DownCheck
    sc.down -> ScoreState.Down
    sc.few -> ScoreState.Few
    else -> ScoreState.Rate(ratePercent(sc))
}

fun ratePercent(sc: MemberScore): Int = (sc.successRate * 100).roundToInt()

/** Not tested yet: no score to show. */
fun untested(sc: MemberScore?): Boolean = sc == null || sc.samples == 0

/**
 * The members to list: those matching the search, fastest first when
 * asked (untested after tested, failed last).
 */
fun shownMembers(g: Group, query: String, byLatency: Boolean, delays: Map<String, Delay>): List<String> {
    val needle = query.trim().lowercase()
    val ms = if (needle.isEmpty()) g.members else g.members.filter { needle in it.lowercase() }
    if (!byLatency) return ms
    fun rank(m: String): Long {
        val d = delays[m] ?: return 1_000_000_000L
        if (d.error != null) return 10_000_000_000L
        return d.ms?.toLong() ?: 1_000_000_000L
    }
    return ms.sortedBy { rank(it) }
}

/** The groups listed under the lines: every group but the main one. */
fun otherGroups(status: Status): List<Group> = status.groups.filter { it.name != status.mainGroup?.name }
