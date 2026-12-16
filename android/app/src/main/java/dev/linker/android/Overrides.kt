package dev.linker.android

import org.json.JSONObject

// Subscription overrides, read only (GET /v1/overrides, and the rules they
// add or take out in GET /v1/rules). They are edited in Linker on a
// computer (web/src/components/Overrides.tsx); the iOS app shows them the
// same way. Never asked for with secrets.

/** A warning about an override: code is like override.no_match. */
data class OverrideWarning(val code: String, val text: String, val node: String?)

/** One override, with how many changes of each kind it makes. */
data class Override(
    val name: String,
    /** "all" or "subscription:<name>". */
    val scope: String,
    /** Absent in the API means on. */
    val enabled: Boolean,
    /** On, and its subscription exists. */
    val active: Boolean,
    val rules: Int,
    val nodes: Int,
    val groups: Int,
    val warnings: List<OverrideWarning>,
) {
    companion object {
        fun parse(o: JSONObject): Override {
            fun count(part: String, vararg keys: String): Int {
                val p = o.optJSONObject(part) ?: return 0
                return keys.sumOf { p.optJSONArray(it)?.length() ?: 0 }
            }
            return Override(
                name = o.optString("name"),
                scope = o.optString("scope"),
                enabled = o.optBoolean("enabled", true),
                active = o.optBoolean("active"),
                rules = count("rules", "prepend", "append", "delete"),
                nodes = count("nodes", "remove", "patch", "add"),
                groups = count("groups", "prepend", "append", "delete") + (o.optJSONObject("groups")?.optJSONObject("members")?.length() ?: 0),
                warnings = o.optJSONArray("warnings").objects().map {
                    OverrideWarning(it.optString("code"), it.optString("text"), it.optString("node").ifEmpty { null })
                },
            )
        }
    }
}

fun parseOverrides(o: JSONObject): List<Override> = o.optJSONArray("overrides").objects().map { Override.parse(it) }

const val SCOPE_ALL = "all"
const val SCOPE_SUB = "subscription:"

/** What a scope's row says: how many overrides, how many off, any warnings. */
data class OverrideScope(val scope: String, val count: Int, val off: Int, val warnings: Boolean)

/** The summary of the overrides with this scope, or null when there are none. */
fun overrideScope(all: List<Override>, scope: String): OverrideScope? {
    val mine = all.filter { it.scope == scope }
    if (mine.isEmpty()) return null
    return OverrideScope(scope, mine.size, mine.count { !it.enabled }, mine.any { it.warnings.isNotEmpty() })
}

/** Subscriptions overrides name that do not exist, in the overrides' order. */
fun orphanScopes(all: List<Override>, subscriptions: List<String>): List<String> =
    all.map { it.scope }
        .filter { it.startsWith(SCOPE_SUB) && it.removePrefix(SCOPE_SUB) !in subscriptions }
        .distinct()
        .map { it.removePrefix(SCOPE_SUB) }

/** An override's status line, as the desktop's: off, waiting, or what it changes (opsSummary). */
sealed interface OverrideStatus {
    data object Off : OverrideStatus
    data object Inactive : OverrideStatus
    data object Nothing : OverrideStatus
    /** Non-zero counts only. */
    data class Ops(val rules: Int, val nodes: Int, val groups: Int) : OverrideStatus
}

fun overrideStatus(o: Override): OverrideStatus = when {
    !o.enabled -> OverrideStatus.Off
    !o.active -> OverrideStatus.Inactive
    o.rules + o.nodes + o.groups == 0 -> OverrideStatus.Nothing
    else -> OverrideStatus.Ops(o.rules, o.nodes, o.groups)
}

/** GET /v1/rules: the rules, and the rules overrides add with where they go. */
data class RuleList(val rules: List<Rule>, val added: List<AddedRule>)

/** A rule an override adds: it goes before rules[before] (rules.size: at the end). */
data class AddedRule(val rule: Rule, val override: String, val before: Int)

fun parseRuleList(o: JSONObject) = RuleList(
    rules = parseRules(o),
    added = o.optJSONArray("overrides").objects().map { AddedRule(Rule.parse(it), it.optString("override"), it.optInt("before")) },
)

/** A row of the Rules screen: one of the rules (numbered), or one an override adds (not numbered). */
sealed interface RuleEntry {
    val rule: Rule

    data class Own(val n: Int, override val rule: Rule) : RuleEntry
    data class Added(val index: Int, override val rule: Rule, val override: String) : RuleEntry
}

/** The rules in the order they are checked, with what overrides add in place. */
fun rulesInPlace(list: RuleList): List<RuleEntry> {
    val byBefore = list.added.withIndex().groupBy { it.value.before.coerceIn(0, list.rules.size) }
    return buildList {
        for (i in 0..list.rules.size) {
            byBefore[i]?.forEach { (k, a) -> add(RuleEntry.Added(k, a.rule, a.override)) }
            if (i < list.rules.size) add(RuleEntry.Own(i + 1, list.rules[i]))
        }
    }
}
