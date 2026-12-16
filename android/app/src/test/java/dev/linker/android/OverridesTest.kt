package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class OverridesTest {
    private val overrides = parseOverrides(
        JSONObject(
            """{"overrides":[
              {"name":"Mine","scope":"all","active":true,
               "rules":{"prepend":["DOMAIN-SUFFIX,mine.example,DIRECT"],"delete":["DOMAIN-SUFFIX,google.com,Proxy"]},
               "groups":{"append":[{"name":"X"}],"members":{"Proxy":{"prepend":["HK"]},"Auto":{"delete":["JP"]}}}},
              {"name":"Waiting","scope":"subscription:gone","enabled":false,"active":false,
               "rules":{"append":["DOMAIN-SUFFIX,later.example,DIRECT"]}},
              {"name":"Tidy","scope":"subscription:Work","active":true,
               "nodes":{"remove":["^Expire"],"patch":[{"match":".*","set":{"udp":true}}]},
               "warnings":[{"override":"Tidy","code":"override.no_match","text":"matches nothing","node":"HK 1"}]},
              {"name":"Empty","scope":"subscription:Work","active":true},
              {"name":"Later","scope":"subscription:gone","active":false}],
             "patch_fields":["udp"]}""",
        ),
    )

    @Test
    fun parse() {
        val mine = overrides[0]
        assertTrue(mine.enabled && mine.active)
        assertEquals(2, mine.rules)
        assertEquals(0, mine.nodes)
        // Prepend, append and delete, plus each group whose members change.
        assertEquals(3, mine.groups)
        assertFalse(overrides[1].enabled)
        assertEquals(2, overrides[2].nodes)
        assertEquals(OverrideWarning("override.no_match", "matches nothing", "HK 1"), overrides[2].warnings.single())
    }

    @Test
    fun scopes() {
        assertEquals(OverrideScope("all", 1, 0, false), overrideScope(overrides, SCOPE_ALL))
        assertEquals(OverrideScope("subscription:Work", 2, 0, true), overrideScope(overrides, "subscription:Work"))
        assertEquals(OverrideScope("subscription:gone", 2, 1, false), overrideScope(overrides, "subscription:gone"))
        assertNull(overrideScope(overrides, "subscription:Home"))
        assertEquals(listOf("gone"), orphanScopes(overrides, listOf("Work", "Home")))
        assertEquals(emptyList<String>(), orphanScopes(emptyList(), listOf("Work")))
    }

    @Test
    fun status() {
        assertEquals(OverrideStatus.Ops(2, 0, 3), overrideStatus(overrides[0]))
        // Off wins over waiting for its subscription.
        assertEquals(OverrideStatus.Off, overrideStatus(overrides[1]))
        assertEquals(OverrideStatus.Nothing, overrideStatus(overrides[3]))
        assertEquals(OverrideStatus.Inactive, overrideStatus(overrides[4]))
    }

    @Test
    fun rulesInPlace() {
        val list = parseRuleList(
            JSONObject(
                """{"rules":[
                  {"type":"DOMAIN-SUFFIX","value":"google.com","policy":"Proxy","line":"DOMAIN-SUFFIX,google.com,Proxy","removed_by":"Mine"},
                  {"type":"MATCH","policy":"DIRECT","line":"MATCH,DIRECT","source":"final"}],
                 "overrides":[
                  {"type":"DOMAIN-SUFFIX","value":"mine.example","policy":"DIRECT","line":"DOMAIN-SUFFIX,mine.example,DIRECT","override":"Mine","before":0},
                  {"type":"DOMAIN-SUFFIX","value":"two.example","policy":"DIRECT","line":"DOMAIN-SUFFIX,two.example,DIRECT","override":"Mine","before":0},
                  {"type":"DOMAIN-SUFFIX","value":"later.example","policy":"DIRECT","line":"DOMAIN-SUFFIX,later.example,DIRECT","override":"Other","before":1},
                  {"type":"DOMAIN","value":"end.example","policy":"DIRECT","line":"DOMAIN,end.example,DIRECT","override":"Other","before":2},
                  {"type":"BOGUS","policy":"","line":"BOGUS,x","override":"Other","before":2,"error":"unknown rule type"}]}""",
            ),
        )
        assertEquals("Mine", list.rules[0].removedBy)
        val rows = rulesInPlace(list)
        assertEquals(
            listOf("+mine.example", "+two.example", "1google.com", "+later.example", "2null", "+end.example", "+null"),
            rows.map { (if (it is RuleEntry.Own) it.n.toString() else "+") + it.rule.value },
        )
        assertEquals("Other", (rows[3] as RuleEntry.Added).override)
        // A rule an override adds that Linker cannot read shows the API's error.
        assertEquals("unknown rule type", rows[6].rule.error)
        // A search keeps the rules' numbers and finds what overrides add.
        assertEquals(listOf("+", "+", "+", "+"), searchRules(rows, "example").map { if (it is RuleEntry.Own) it.n.toString() else "+" })
        assertEquals(listOf(2), searchRules(rows, "match").map { (it as RuleEntry.Own).n })
        // The override's name finds what it adds and what it takes out.
        assertEquals(listOf("mine.example", "two.example", "google.com"), searchRules(rows, "mine").map { it.rule.value })
        assertEquals(listOf("later.example", "end.example", null), searchRules(rows, "other").map { it.rule.value })
    }
}
