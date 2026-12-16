package dev.linker.android

import org.json.JSONObject

// Rules and modules, read only (GET /v1/rules, GET /v1/modules). They are
// edited on the desktop (web/src/pages/Rules.tsx, components/Modules.tsx);
// the iOS app shows them the same way (ios/App/Views/RulesModulesView.swift).

/** One rule, in match order. */
data class Rule(
    val type: String,
    val value: String?,
    val policy: String,
    /** The rule as written. */
    val line: String,
    /** AND / OR / NOT: shown as written. */
    val logical: Boolean,
    /** Which page wrote it: device, app, browser, site, category, list, final or manual. */
    val source: String?,
    /** Why Linker cannot read it. */
    val error: String?,
    /** The override that takes this rule out (it stays in the profile). */
    val removedBy: String? = null,
) {
    companion object {
        fun parse(o: JSONObject) = Rule(
            type = o.optString("type"),
            value = o.optString("value").ifEmpty { null },
            policy = o.optString("policy"),
            line = o.optString("line"),
            logical = o.optJSONArray("conditions") != null,
            source = o.optString("source").ifEmpty { null },
            error = o.optString("error").ifEmpty { null },
            removedBy = o.optString("removed_by").ifEmpty { null },
        )
    }
}

fun parseRules(o: JSONObject): List<Rule> = o.optJSONArray("rules").objects().map { Rule.parse(it) }

/** What a rule's row says: "Everything else" for the final rule, else "TYPE value" or the line. */
sealed interface RuleText {
    data object EverythingElse : RuleText
    data class Text(val text: String) : RuleText
}

fun ruleText(r: Rule): RuleText {
    val type = r.type.uppercase()
    if (type == "MATCH" || type == "FINAL") return RuleText.EverythingElse
    if (!r.value.isNullOrEmpty() && !r.logical) return RuleText.Text("$type ${r.value}")
    return RuleText.Text(r.line)
}

/** The source tag a rule gets, as the desktop tags it; the person's own rules have none. */
fun ruleSourceTag(r: Rule): String? = r.source?.takeIf { it.isNotEmpty() && it != "manual" && it != "final" }

/** The rows matching a search (in the rule, its policy or its override), keeping their numbers. */
fun searchRules(entries: List<RuleEntry>, query: String): List<RuleEntry> {
    val needle = query.trim().lowercase()
    return entries.filter { e ->
        // The override that adds or takes out a rule counts too, as on iOS.
        val by = if (e is RuleEntry.Added) e.override else e.rule.removedBy.orEmpty()
        needle.isEmpty() || needle in "${e.rule.line} ${e.rule.policy} $by".lowercase()
    }
}

/** A part of a module Linker did not take, and why. */
data class ModuleSkip(val section: String, val line: Int, val lines: Int, val code: String, val key: String?, val reason: String?) {
    companion object {
        fun parse(o: JSONObject) = ModuleSkip(
            o.optString("section"), o.optInt("line"), o.optInt("lines"), o.optString("code"),
            o.optString("key").ifEmpty { null }, o.optString("reason").ifEmpty { null },
        )
    }
}

/** One module, in the order modules apply. */
data class Module(
    val name: String,
    val description: String?,
    /** "text", or its https address (masked by the daemon). */
    val source: String,
    val remote: Boolean,
    val enabled: Boolean,
    /** Where rules naming an unknown policy go: proxy, auto, direct or node:<name>. */
    val via: String,
    val rules: List<String>,
    val hosts: Int,
    val dnsPolicy: Int,
    val skipped: List<ModuleSkip>,
    /** Rules not used now (a rule list that is not subscribed). */
    val leftOut: List<String>,
    val lastError: String?,
    /** A newer version is waiting. */
    val hasUpdate: Boolean,
) {
    companion object {
        fun parse(o: JSONObject) = Module(
            name = o.optString("name"),
            description = o.optString("description").ifEmpty { null },
            source = o.optString("source"),
            remote = o.optBoolean("remote"),
            enabled = o.optBoolean("enabled"),
            via = o.optString("via"),
            rules = o.optJSONArray("rules").strings(),
            hosts = o.optInt("hosts"),
            dnsPolicy = o.optInt("dns_policy"),
            skipped = o.optJSONArray("skipped").objects().map { ModuleSkip.parse(it) },
            leftOut = o.optJSONArray("left_out").strings(),
            lastError = o.optString("last_error").ifEmpty { null },
            hasUpdate = o.has("update") && !o.isNull("update"),
        )
    }
}

fun parseModules(o: JSONObject): List<Module> = o.optJSONArray("modules").objects().map { Module.parse(it) }
