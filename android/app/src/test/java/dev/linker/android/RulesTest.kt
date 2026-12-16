package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class RulesTest {
    private val rules = parseRules(
        JSONObject(
            """{"rules":[
              {"type":"IP-CIDR","value":"192.168.1.5/32","policy":"DIRECT","line":"IP-CIDR,192.168.1.5/32,DIRECT","source":"device"},
              {"type":"DOMAIN-SUFFIX","value":"google.com","policy":"Proxy","line":"DOMAIN-SUFFIX,google.com,Proxy","source":"manual"},
              {"type":"AND","policy":"REJECT","line":"AND,((DOMAIN,a.com),(DST-PORT,443)),REJECT","conditions":[{},{}]},
              {"type":"BOGUS","policy":"","line":"BOGUS,x","error":"unknown rule type"},
              {"type":"MATCH","policy":"DIRECT","line":"MATCH,DIRECT","source":"final"}]}""",
        ),
    )

    @Test
    fun texts() {
        assertEquals(RuleText.Text("IP-CIDR 192.168.1.5/32"), ruleText(rules[0]))
        // Logical rules as written.
        assertEquals(RuleText.Text("AND,((DOMAIN,a.com),(DST-PORT,443)),REJECT"), ruleText(rules[2]))
        assertEquals(RuleText.EverythingElse, ruleText(rules[4]))
        assertEquals("unknown rule type", rules[3].error)
    }

    @Test
    fun tags() {
        assertEquals("device", ruleSourceTag(rules[0]))
        assertNull(ruleSourceTag(rules[1]))
        assertNull(ruleSourceTag(rules[4]))
    }

    @Test
    fun searchKeepsNumbers() {
        val rows = rulesInPlace(RuleList(rules, emptyList()))
        val hits = searchRules(rows, " PROXY ")
        assertEquals(listOf(2), hits.map { (it as RuleEntry.Own).n })
        assertEquals(5, searchRules(rows, "").size)
    }

    @Test
    fun modules() {
        val ms = parseModules(
            JSONObject(
                """{"modules":[{"name":"Ads","source":"https://example.com/***","remote":true,"enabled":true,"via":"proxy",
                  "rules":["DOMAIN,ad.com,REJECT"],"hosts":2,"dns_policy":1,
                  "skipped":[{"section":"Script","line":12,"code":"script","reason":"scripts are never run"},
                             {"section":"MITM","lines":3,"code":"mitm"}],
                  "left_out":["RULE-SET,https://x/list,REJECT"],"update":{"rules":[]}},
                 {"name":"Mine","source":"text","remote":false,"enabled":false,"via":"node:HK","rules":[],"hosts":0,"dns_policy":0}]}""",
            ),
        )
        val ads = ms[0]
        assertTrue(ads.enabled && ads.remote && ads.hasUpdate)
        assertEquals(2, ads.skipped.size)
        assertEquals(12, ads.skipped[0].line)
        assertEquals(3, ads.skipped[1].lines)
        assertEquals(1, ads.leftOut.size)
        assertFalse(ms[1].hasUpdate)
        assertEquals("node:HK", ms[1].via)
    }
}
