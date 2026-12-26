package dev.linker.android

// How the Lines page arranges the main group's lines, apart from the
// screen: the desktop's rules (web/src/pages/Locations.tsx, v0.3.9) and the
// iOS app's (#92). A line is a name with what the filters need.

/** One line, with what filtering and grouping need. */
data class LineInfo(
    val name: String,
    /** Country code, or "?" when unknown. */
    val region: String,
    /** "manual" or "sub:<name>". */
    val source: String,
    /** Lowercased name, nickname, place: what search looks in. */
    val text: String,
)

/** How lines are grouped into sections. */
enum class LineGrouping(val key: String) {
    Place("place"), Subscription("sub"), None("none");

    companion object {
        fun of(key: String?) = entries.firstOrNull { it.key == key } ?: Place
    }
}

/** A section of lines: its key (region, source, or "" when not grouped) and lines. */
data class LineSection<T : Any>(val key: String, val lines: List<T>)

/**
 * The lines shown: those matching the search, region and source (a
 * remembered region or source that is gone shows all), grouped, and sorted
 * fastest first when asked (untested after tested, failed last).
 * Sections by place put the biggest first and unknown places last;
 * sections by subscription put lines added by hand first.
 */
fun <T : Any> arrangeLines(
    all: List<T>,
    info: (T) -> LineInfo,
    query: String,
    region: String,
    source: String,
    grouping: LineGrouping,
    bySpeed: Boolean,
    delays: Map<String, Delay>,
): List<LineSection<T>> {
    val needle = query.trim().lowercase()
    val regionOn = activeFilter(region, all.map { info(it).region })
    val sourceOn = activeFilter(source, all.map { info(it).source })
    var rows = all.filter { l ->
        val i = info(l)
        (needle.isEmpty() || needle in i.text) && (regionOn == ALL || i.region == regionOn) && (sourceOn == ALL || i.source == sourceOn)
    }
    if (bySpeed) rows = rows.sortedBy { speedRank(delays[info(it).name]) }
    return when (grouping) {
        LineGrouping.None -> if (rows.isEmpty()) emptyList() else listOf(LineSection("", rows))
        LineGrouping.Place -> rows.groupBy { info(it).region }.entries
            .sortedWith(compareBy({ it.key == UNKNOWN_REGION }, { -it.value.size }))
            .map { LineSection(it.key, it.value) }
        LineGrouping.Subscription -> rows.groupBy { info(it).source }.entries
            .sortedWith(compareBy({ it.key != MANUAL_SOURCE }, { it.key }))
            .map { LineSection(it.key, it.value) }
    }
}

/** A remembered filter that still matches a line, else "all". */
fun activeFilter(value: String, present: List<String>): String = if (value != ALL && value in present) value else ALL

/** Fastest first; untested after tested; failed last. */
fun speedRank(d: Delay?): Long = when {
    d == null -> 1_000_000_000L
    d.error != null -> 10_000_000_000L
    else -> d.ms?.toLong() ?: 1_000_000_000L
}

/**
 * The region chips in one row: the [top] regions with the most lines, and
 * the chosen one even when it is not among them; null when the rest go
 * under "N more". Unknown places are never among the top ones.
 */
fun regionChips(counts: Map<String, Int>, chosen: String, top: Int = 5): Pair<List<String>, Int> {
    val order = counts.entries.sortedWith(compareBy({ it.key == UNKNOWN_REGION }, { -it.value })).map { it.key }
    if (order.size <= top) return order to 0
    val shown = order.take(top).toMutableList()
    if (chosen != ALL && chosen in order && chosen !in shown) shown += chosen
    return shown to (order.size - shown.size)
}

const val ALL = "all"
const val UNKNOWN_REGION = "?"
const val MANUAL_SOURCE = "manual"

/** The list is at its very top: a page just opened, not one come back to. */
fun atTop(firstIndex: Int, firstOffset: Int): Boolean = firstIndex == 0 && firstOffset == 0

/**
 * [text], or when it does not fit, its start and its end with "…" for the
 * middle, as long as fits: line names often share a long start, and the end
 * tells them apart (V2EX #346). Never cuts inside a character.
 */
fun cutMiddle(text: String, fits: (String) -> Boolean): String {
    if (fits(text)) return text
    val at = java.text.BreakIterator.getCharacterInstance().run {
        setText(text)
        generateSequence(first()) { next() }.takeWhile { it != java.text.BreakIterator.DONE }.toList()
    }
    // Keeps n characters, the odd one at the end.
    fun cut(n: Int) = text.substring(0, at[n / 2]).trimEnd() + "…" + text.substring(at[at.lastIndex - (n - n / 2)]).trimStart()
    var best = 0
    var low = 1
    var high = at.lastIndex - 1
    while (low <= high) {
        val n = (low + high) / 2
        if (fits(cut(n))) {
            best = n
            low = n + 1
        } else {
            high = n - 1
        }
    }
    return cut(best)
}
