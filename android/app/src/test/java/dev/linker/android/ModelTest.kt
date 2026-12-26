package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ModelTest {
    private fun status(json: String) = Status.parse(JSONObject(json))

    private val groups = """
        "groups": [
          {"name": "Proxy", "type": "select", "members": ["Auto", "HK", "JP", "DIRECT"], "selected": "Auto"},
          {"name": "Auto", "type": "url-test", "members": ["HK", "JP"], "selected": "JP", "now": "JP"}
        ]
    """

    @Test
    fun followsNestedGroupsToTheExit() {
        val s = status("""{"running": true, "mode": "rule", "nodes": 2, $groups, "nicknames": {"JP": "Tokyo"}}""")
        assertEquals("Proxy", s.mainGroup?.name)
        assertEquals("Auto", s.autoMember)
        assertEquals("JP", s.exitNode)
        assertEquals("Tokyo", s.label("JP"))
        assertEquals("HK", s.label("HK"))
    }

    @Test
    fun aNodeChosenByHandIsTheExit() {
        val s = status("""{"running": false, "mode": "global", "nodes": 2, "groups": [{"name": "Proxy", "type": "select", "members": ["HK"], "selected": "HK"}]}""")
        assertEquals("HK", s.exitNode)
        assertNull(s.autoMember)
        assertEquals("global", s.mode)
    }

    @Test
    fun offersAnAutomaticGroupOnlyWhereThereIsNone() {
        fun main(members: String, more: String = "") =
            status("""{"running": true, "mode": "rule", "nodes": 2, "groups": [{"name": "Proxy", "type": "select", "members": [$members], "selected": "HK"}$more]}""")
        assertEquals(true, main(""""HK", "JP", "DIRECT"""").canAddAuto)
        // One line is nothing to pick from; DIRECT and groups are no lines.
        val media = """, {"name": "Media", "type": "select", "members": ["HK"], "selected": "HK"}"""
        assertEquals(false, main(""""HK", "DIRECT", "Media"""", media).canAddAuto)
        // A smart group is automatic too: Linker would refuse a second one.
        val smart = main(""""HK", "JP", "Best"""", """, {"name": "Best", "type": "smart", "members": ["HK", "JP"], "selected": "HK"}""")
        assertEquals("Best", smart.autoMember)
        assertEquals(false, smart.canAddAuto)
        assertEquals(false, status("""{"running": false, "mode": "rule", "nodes": 0}""").canAddAuto)
    }

    @Test
    fun theMainGroupMadeAutomaticIsLost() {
        val auto = """{"name": "Proxy", "type": "url-test", "members": ["HK", "JP"], "selected": "HK"}"""
        val app = """{"name": "App: x", "type": "select", "members": ["HK", "JP"], "selected": "HK"}"""
        fun of(vararg groups: String) = status("""{"running": true, "mode": "rule", "nodes": 2, "groups": [${groups.joinToString()}]}""")
        assertEquals(true, of(auto).lostMainGroup)
        assertEquals(false, of(auto).canAddAuto)
        // An app's own group is not the one to choose lines in.
        assertNull(of(app, auto).mainGroup)
        assertEquals(true, of(app, auto).lostMainGroup)
        assertEquals(false, of(app).lostMainGroup)
        val main = """{"name": "Main", "type": "select", "members": ["Proxy", "HK"], "selected": "HK"}"""
        assertEquals("Main", of(auto, main).mainGroup?.name)
        assertEquals(false, of(auto, main).lostMainGroup)
        // Nothing to choose in any group, or no groups at all: no lines to bring back.
        assertEquals(false, of("""{"name": "Proxy", "type": "url-test", "members": ["DIRECT"], "selected": "DIRECT"}""").lostMainGroup)
        assertEquals(false, status("""{"running": false, "mode": "rule", "nodes": 0}""").lostMainGroup)
    }

    @Test
    fun noGroupsNoLine() {
        val s = status("""{"running": false, "mode": "rule", "nodes": 0}""")
        assertNull(s.mainGroup)
        assertNull(s.exitNode)
    }

    @Test
    fun latencyQualityUsesTheDesktopThresholds() {
        assertEquals(Quality.Great, qualityOf(Delay(199, null)))
        assertEquals(Quality.Ok, qualityOf(Delay(200, null)))
        assertEquals(Quality.Slow, qualityOf(Delay(500, null)))
        assertEquals(Quality.Down, qualityOf(Delay(null, "timeout")))
        assertEquals(Quality.Unknown, qualityOf(null))
        val d = parseDelays(JSONObject("""{"delays": {"HK": {"ms": 64, "at": "x"}, "JP": {"error": "timeout", "at": "x"}}}"""))
        assertEquals(Delay(64, null), d["HK"])
        assertEquals(Delay(null, "timeout"), d["JP"])
    }

    @Test
    fun aFailedTestSaysWhyAsTheDesktopDoes() {
        assertNull(delayFailure(null))
        assertNull(delayFailure(Delay(64, null)))
        assertEquals(DelayFailure(R.string.quality_timeout), delayFailure(Delay(null, "deadline exceeded", "delay.timeout")))
        assertEquals(DelayFailure(R.string.quality_down, R.string.delay_tls), delayFailure(Delay(null, "tls: x509: ...", "delay.tls")))
        assertEquals(DelayFailure(R.string.quality_down, R.string.delay_refused), delayFailure(Delay(null, "dial tcp: ...", "delay.refused")))
        val url = "Head \"https://www.gstatic.com/generate_204\": "
        assertEquals("unexpected status", delayFailure(Delay(null, url + "unexpected status", "delay.failed"))!!.raw)
        assertEquals("unexpected status", delayFailure(Delay(null, "unexpected status"))!!.raw)
    }

    @Test
    fun speeds() {
        assertEquals("820 B/s", dev.linker.android.ui.rate(820))
        assertEquals("1.4 MB/s", dev.linker.android.ui.rate(1_400_000))
    }
}
