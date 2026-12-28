package dev.linker.android

import org.json.JSONObject
import java.time.LocalDate

// The Data usage page (the desktop's web/src/pages/Stats.tsx) apart from
// the screen: GET /v1/stats and GET /v1/stats/series, parsed, and the sums
// the tiles show.

/** Bytes up and down. */
data class Bytes(val up: Long, val down: Long) {
    val total get() = up + down
    operator fun plus(o: Bytes) = Bytes(up + o.up, down + o.down)

    companion object {
        val Zero = Bytes(0, 0)
        internal fun of(o: JSONObject) = Bytes(o.optLong("up"), o.optLong("down"))
    }
}

/** A day (2006-01-02) or month (2006-01) and its bytes. */
data class UsageDay(val date: String, val bytes: Bytes)

/** GET /v1/stats: the last days and every month kept, oldest first. */
data class Usage(val days: List<UsageDay>, val months: List<UsageDay>) {
    /** Bytes in the last [n] days, today included. */
    fun lastDays(n: Int, today: LocalDate = LocalDate.now()): Bytes {
        val since = today.minusDays((n - 1).toLong()).toString()
        return days.filter { it.date >= since }.fold(Bytes.Zero) { a, d -> a + d.bytes }
    }

    fun day(date: LocalDate): Bytes = days.firstOrNull { it.date == date.toString() }?.bytes ?: Bytes.Zero

    /** This month's bytes: the newest month kept. */
    val thisMonth: Bytes get() = months.lastOrNull()?.bytes ?: Bytes.Zero

    companion object {
        fun parse(o: JSONObject) = Usage(
            o.optJSONArray("days").objects().map { UsageDay(it.optString("date"), Bytes.of(it)) },
            o.optJSONArray("months").objects().map { UsageDay(it.optString("date"), Bytes.of(it)) },
        )
    }
}

/** One app or line over time: its total and one point per bucket. Other: the rest, last. */
data class SeriesItem(val name: String, val bytes: Bytes, val series: List<Bytes>, val other: Boolean)

/** GET /v1/stats/series: by app or line, for today (hourly) or the last 7 or 30 days (daily). */
data class UsageSeries(val by: String, val range: String, val buckets: List<String>, val total: List<Bytes>, val bytes: Bytes, val items: List<SeriesItem>) {
    val hourly get() = buckets.firstOrNull()?.contains('T') == true

    companion object {
        fun parse(o: JSONObject) = UsageSeries(
            by = o.optString("by"),
            range = o.optString("range"),
            buckets = o.optJSONArray("buckets").strings(),
            total = o.optJSONArray("total").objects().map { Bytes.of(it) },
            bytes = Bytes.of(o),
            items = o.optJSONArray("items").objects().map { x ->
                SeriesItem(x.optString("name"), Bytes.of(x), x.optJSONArray("series").objects().map { Bytes.of(it) }, x.optBoolean("other"))
            },
        )
    }
}

/** A bucket's short label: 2006-01-02T15 is 15:00, 2006-01-02 is 01-02. */
fun bucketLabel(b: String): String = if ('T' in b) b.substring(11, 13) + ":00" else b.drop(5)
