package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PolicyTest {
    private fun group(json: String) = Group.parse(JSONObject(json))

    @Test
    fun parsesSmartGroup() {
        val g = group(
            """{"name":"Smart","type":"smart","members":["HK","JP"],"selected":"JP",
               "scores":{"HK":{"score":2,"success_rate":0,"samples":1,"few":true,"down":true,"down_reason":"check"},
                         "JP":{"score":85,"success_rate":0.99,"latency_ms":110,"samples":20}},
               "last_switch":{"from":"HK","to":"JP","reason":"HK is down (health check failed); JP 85 (…)","failover":true,"at":"2026-12-02T07:00:00Z"}}""",
        )
        val hk = g.scores!!.getValue("HK")
        assertNull(hk.latencyMs)
        assertEquals(ScoreState.DownCheck, scoreState(hk))
        assertEquals(ScoreState.Rate(99), scoreState(g.scores!!.getValue("JP")))
        assertEquals(SwitchWhy.DownCheck, switchWhy(g.lastSwitch!!))
        assertFalse(untested(hk))
        assertTrue(untested(null))
    }

    @Test
    fun scoreStates() {
        fun sc(down: Boolean = false, reason: String? = null, failures: Int = 0, few: Boolean = false, rate: Double = 0.5) =
            MemberScore(50, rate, null, 5, few, down, reason, failures)
        assertEquals(ScoreState.DownFailures(3), scoreState(sc(down = true, reason = "failures", failures = 3)))
        assertEquals(ScoreState.Down, scoreState(sc(down = true)))
        // Few results: no percentage, even when one failed.
        assertEquals(ScoreState.Few, scoreState(sc(few = true, rate = 0.0)))
        assertEquals(ScoreState.Rate(51), scoreState(sc(rate = 0.506)))
    }

    @Test
    fun fallbackReasons() {
        val g = group(
            """{"name":"FB","type":"fallback","members":["A","B","C"],"selected":"C",
               "unhealthy":{"A":"health check failed: timeout","B":"3 connection failures in a row: connection refused"}}""",
        )
        assertTrue(onBackup(g))
        assertEquals(listOf("A", "B"), skippedMembers(g))
        assertEquals(DownReason.Check("timeout"), downReason(g.unhealthy["A"]))
        assertEquals(DownReason.Failures(3, "connection refused"), downReason(g.unhealthy["B"]))
        assertEquals(DownReason.Unknown, downReason(g.unhealthy["C"]))
        assertEquals(DownReason.Other("something new"), downReason("something new"))
        assertFalse(onBackup(g.copy(selected = "A")))
    }

    @Test
    fun switchReasons() {
        fun sw(reason: String, failover: Boolean) = GroupSwitch("HK", "JP", reason, failover, "")
        assertEquals(SwitchWhy.Better, switchWhy(sw("JP 85 (99% success, 110 ms) scores better than HK 70", false)))
        assertEquals(SwitchWhy.DownFailures(3), switchWhy(sw("HK is down (3 connection failures in a row); JP 85", true)))
        assertEquals(SwitchWhy.Down, switchWhy(sw("HK is down", true)))
        assertEquals(SwitchWhy.SpeedTest, switchWhy(sw("JP was fastest in a speed test (JP 80 ms, HK 300 ms)", false)))
        assertEquals(SwitchWhy.Tested, switchWhy(sw("JP 85 (99% success, 110 ms) tested good; HK is not tested yet", false)))
        assertEquals(SwitchWhy.FirstConnect, switchWhy(GroupSwitch("", "JP", "JP was first to connect at start; nothing was tested yet", false, "")))
        assertEquals(SwitchWhy.FirstHealth, switchWhy(GroupSwitch("", "JP", "JP 85 (99% success, 110 ms) answered the health check first", false, "")))
    }

    @Test
    fun currentAndKind() {
        val auto = Group("Auto", "url-test", listOf("HK", "JP"), "HK", null)
        assertEquals("HK", currentText(auto))
        assertEquals("Auto → JP", currentText(Group("Proxy", "select", listOf("Auto"), "Auto", "JP")))
        assertNull(currentText(Group("LB", "load-balance", listOf("HK"), "HK", null, strategy = "round-robin")))
        assertEquals("select", groupKind("relay"))
        assertEquals("smart", groupKind("smart"))
    }

    @Test
    fun searchAndSort() {
        val g = Group("G", "select", listOf("HK 01", "JP 01", "US 01", "HK 02"), "HK 01", null)
        val delays = mapOf("HK 01" to Delay(300, null), "JP 01" to Delay(80, null), "US 01" to Delay(null, "timeout"))
        assertEquals(listOf("HK 01", "HK 02"), shownMembers(g, " hk ", false, delays))
        // Fastest first; untested after tested; failed last.
        assertEquals(listOf("JP 01", "HK 01", "HK 02", "US 01"), shownMembers(g, "", true, delays))
    }

    @Test
    fun nodeKinds() {
        val o = JSONObject(
            """{"nodes":[{"name":"a","type":"vless","transport":{"type":"grpc"},"tls":{"reality":{"short_id":"x"}}},
                         {"name":"b","type":"shadowsocks"}]}""",
        )
        assertEquals(mapOf("a" to "vless · grpc · reality", "b" to "shadowsocks"), parseNodeKinds(o))
    }
}
