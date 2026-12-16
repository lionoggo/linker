package dev.linker.android

import org.junit.Assert.assertEquals
import org.junit.Test

class LinesTest {
    private val lines = listOf(
        LineInfo("HK 01", "HK", "sub:A", "hk 01 hong kong"),
        LineInfo("HK 02", "HK", "sub:B", "hk 02 hong kong"),
        LineInfo("JP 01", "JP", "sub:A", "jp 01 tokyo"),
        LineInfo("Mine", "?", "manual", "mine"),
    )
    private val delays = mapOf("HK 01" to Delay(300, null), "JP 01" to Delay(80, null), "HK 02" to Delay(null, "timeout"))

    private fun arrange(query: String = "", region: String = ALL, source: String = ALL, grouping: LineGrouping = LineGrouping.Place, bySpeed: Boolean = false) =
        arrangeLines(lines, { it }, query, region, source, grouping, bySpeed, delays).map { s -> s.key to s.lines.map { it.name } }

    @Test
    fun groupsByPlaceBiggestFirstUnknownLast() {
        assertEquals(listOf("HK" to listOf("HK 01", "HK 02"), "JP" to listOf("JP 01"), "?" to listOf("Mine")), arrange())
    }

    @Test
    fun groupsBySubscriptionManualFirst() {
        assertEquals(listOf("manual", "sub:A", "sub:B"), arrange(grouping = LineGrouping.Subscription).map { it.first })
    }

    @Test
    fun filtersAndSorts() {
        assertEquals(listOf("" to listOf("HK 01", "HK 02")), arrange(query = " HONG ", grouping = LineGrouping.None))
        assertEquals(listOf("HK" to listOf("HK 01")), arrange(region = "HK", source = "sub:A"))
        // A remembered region that is gone shows everything.
        assertEquals(4, arrange(region = "US", grouping = LineGrouping.None).single().second.size)
        // Fastest first; untested after tested; failed last.
        assertEquals(listOf("JP 01", "HK 01", "Mine", "HK 02"), arrange(grouping = LineGrouping.None, bySpeed = true).single().second)
    }

    @Test
    fun regionChipsKeepTheChosenOne() {
        val counts = mapOf("HK" to 9, "JP" to 8, "US" to 7, "SG" to 6, "TW" to 5, "DE" to 1, "?" to 20)
        assertEquals(listOf("HK", "JP", "US", "SG", "TW") to 2, regionChips(counts, ALL))
        assertEquals(listOf("HK", "JP", "US", "SG", "TW", "DE") to 1, regionChips(counts, "DE"))
        assertEquals(listOf("HK", "JP") to 0, regionChips(mapOf("JP" to 1, "HK" to 2), ALL))
    }
}
