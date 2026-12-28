package dev.linker.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDate

class UsageTest {
    @Test
    fun sums() {
        val u = Usage.parse(
            JSONObject(
                """{"days":[{"date":"2026-12-10","up":1,"down":2},{"date":"2026-12-17","up":10,"down":20},{"date":"2026-12-18","up":100,"down":200}],
                "months":[{"date":"2026-11","up":5,"down":5},{"date":"2026-12","up":111,"down":222}]}""",
            ),
        )
        val today = LocalDate.parse("2026-12-18")
        assertEquals(Bytes(100, 200), u.day(today))
        assertEquals(Bytes(10, 20), u.day(today.minusDays(1)))
        assertEquals(Bytes(110, 220), u.lastDays(7, today))
        assertEquals(Bytes(111, 222), u.lastDays(30, today))
        assertEquals(Bytes(111, 222), u.thisMonth)
        assertEquals(Bytes.Zero, Usage(emptyList(), emptyList()).thisMonth)
    }

    @Test
    fun series() {
        val s = UsageSeries.parse(
            JSONObject(
                """{"by":"app","range":"today","buckets":["2026-12-18T00","2026-12-18T01"],"total":[{"up":1,"down":2},{"up":3,"down":4}],"up":4,"down":6,
                "items":[{"name":"org.telegram.messenger","up":3,"down":5,"series":[{"up":1,"down":2},{"up":2,"down":3}]},{"name":"Other","up":1,"down":1,"series":[],"other":true}]}""",
            ),
        )
        assertTrue(s.hourly)
        assertEquals(10L, s.bytes.total)
        assertEquals("org.telegram.messenger", s.items[0].name)
        assertTrue(s.items[1].other)
        assertEquals("01:00", bucketLabel(s.buckets[1]))
        assertEquals("12-18", bucketLabel("2026-12-18"))
    }
}
