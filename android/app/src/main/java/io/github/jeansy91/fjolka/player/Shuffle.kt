package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import java.util.Collections
import java.util.TreeSet
import kotlin.random.Random

/**
 * The web app's shuffle (web/src/lib/shuffle.ts) without the listening history:
 * artists, and within them albums, are spread evenly instead of playing in
 * clumps, and an artist's songs are kept [ARTIST_GAP] places apart where the
 * list allows it. The artists of a joint credit count one by one.
 */
object Shuffle {
    /** Songs of one artist are at least this many places apart where possible. */
    const val ARTIST_GAP = 8

    // How far mend looks for a song to swap with, and how many swaps it tries in
    // all; that keeps long lists quick.
    private const val REACH = 200
    private const val TRIES = 100_000

    private class Placed<T>(val item: T, val pos: Double)

    // A group's songs still to be placed and its gap.
    private class Group<T>(val number: Int, val songs: ArrayDeque<Placed<T>>, val gap: Int) {
        val left get() = songs.size

        // The places the remaining songs take up at the gap.
        val need get() = (left - 1) * gap + 1
        val pos get() = songs.first().pos
    }

    /** A new order; `after` are the songs that play before the list, oldest first: they count for the artists' distance. */
    fun <T> of(list: List<T>, after: List<Track> = emptyList(), random: Random = Random, track: (T) -> Track): List<T> {
        // How many songs of the list each person is on.
        val count = HashMap<Long, Int>()
        for (item in list) for (person in track(item).persons) count.merge(person, 1, Int::plus)
        // A song goes with its person who is on the most songs (the first one of equals).
        val groups = list.groupBy { item -> track(item).persons.maxBy { count.getValue(it) } }.values.map { songs ->
            val albums = songs.groupBy { track(it).albumId }.values
                .flatMap { place(it.shuffled(random), random) }.sortedBy { it.pos }.map { it.item }
            ArrayDeque(if (songs.size == 1) listOf(Placed(songs[0], random.nextDouble())) else place(albums, random))
        }
        return separate(groups, after.takeLast(ARTIST_GAP - 1).map { it.persons }, count, list.size) { track(it).persons }
    }

    private fun <T> place(songs: List<T>, random: Random): List<Placed<T>> {
        val offset = random.nextDouble() * 0.8
        return songs.mapIndexed { i, item -> Placed(item, (i + offset + random.nextDouble() * 0.2) / songs.size) }
    }

    // Merges by position, keeping each person's songs its gap apart where the
    // numbers allow it: ARTIST_GAP places, less for an artist with too many songs
    // for that. An artist whose songs only just fit into what is left goes as
    // soon as it may, and one with half of what is left has to go now.
    private fun <T> separate(
        songs: List<ArrayDeque<Placed<T>>>,
        before: List<List<Long>>,
        count: Map<Long, Int>,
        size: Int,
        persons: (T) -> List<Long>,
    ): List<T> {
        fun gap(person: Long) = (size / count.getValue(person)).coerceIn(2, ARTIST_GAP)
        // The songs of each group; the groups are emptied while merging.
        val all = songs.map { list -> list.map { it.item } }
        // A group has the gap of the person it goes by, who is on the most of its first song.
        val groups = songs.mapIndexed { number, list -> Group(number, list, persons(list.first().item).minOf(::gap)) }
        // Where each person played last; the songs before the list have negative places.
        val last = HashMap<Long, Int>()
        before.forEachIndexed { i, who -> who.forEach { last[it] = i - before.size } }
        fun who(group: Group<T>) = persons(group.songs.first().item)
        // How many places the group's next song is short of the gaps of its persons.
        fun short(group: Group<T>, at: Int) = who(group).maxOf { p -> last[p]?.let { gap(p) - (at - it) } ?: Int.MIN_VALUE }
        fun allowed(group: Group<T>, at: Int) = short(group, at) <= 0
        // The artists by the number of songs they have left, and by the position of their next one.
        val byCount = Array((groups.maxOfOrNull { it.left } ?: 0) + 1) { LinkedHashSet<Group<T>>() }
        val byPos = TreeSet<Group<T>>(compareBy<Group<T>> { it.pos }.thenBy { it.number })
        // Urgent artists (only a few can be at a time) and when the others get there.
        val urgent = LinkedHashSet<Group<T>>()
        val due = Array(size + 1) { mutableListOf<Group<T>>() }
        fun add(group: Group<T>, total: Int) {
            if (group.left == 0) return
            byCount[group.left].add(group)
            byPos.add(group)
            if (group.need >= total) urgent.add(group) else due[group.need].add(group)
        }
        groups.forEach { add(it, size) }

        val out = ArrayList<T>(size)
        var previous = before.lastOrNull().orEmpty()
        fun repeats(group: Group<T>) = who(group).any { it in previous }
        var max = byCount.size - 1
        while (out.size < size) {
            val at = out.size
            val total = size - at
            while (byCount[max].isEmpty()) max--
            due[total].forEach { if (it.left > 0 && it.need == total) urgent.add(it) }
            val big = byCount[max].first()
            // With more songs of one artist than the others can separate, it may follow itself.
            val dominated = 2 * max > total + 1
            val pick = if (2 * max > total && !repeats(big) && (!dominated || at > 0)) {
                big
            } else {
                urgent.filter { allowed(it, at) }.minWithOrNull(compareByDescending<Group<T>> { it.need }.thenBy { it.pos })
                    // The next by position among those far enough back.
                    ?: byPos.firstOrNull { allowed(it, at) || (dominated && at > 0 && it === big) }
                    // None: the one closest to its gap, not the same again if that can be helped.
                    ?: byPos.minWith(
                        compareBy<Group<T>> { (if (repeats(it)) ARTIST_GAP else 0) + short(it, at) }
                            .thenByDescending { it.need },
                    )
            }
            byCount[pick.left].remove(pick)
            byPos.remove(pick)
            urgent.remove(pick)
            previous = who(pick)
            previous.forEach { last[it] = at }
            out.add(pick.songs.removeFirst().item)
            add(pick, total - 1)
        }
        // A person in several groups can be left over too close, mostly at the end.
        val groupOf = HashMap<Long, Int>()
        val shared = songs.indices.any { a -> all[a].any { item -> persons(item).any { groupOf.getOrPut(it) { a } != a } } }
        if (shared) mend(out, before, ::gap, persons)
        return out
    }

    // Swaps each song that is too close to an earlier one with the nearest song
    // where both then keep all their persons' gaps.
    private fun <T> mend(list: MutableList<T>, before: List<List<Long>>, gap: (Long) -> Int, persons: (T) -> List<Long>) {
        fun who(i: Int) = if (i < 0) before.getOrNull(before.size + i) else list.getOrNull(i)?.let(persons)
        fun near(i: Int, step: Int) = persons(list[i]).any { p -> (1 until gap(p)).any { who(i + step * it)?.contains(p) == true } }
        fun fits(i: Int) = !near(i, -1) && !near(i, 1)
        var tries = TRIES
        for (i in list.indices) {
            if (tries == 0) break
            if (!near(i, -1)) continue
            for (d in 1..2 * REACH) {
                if (tries == 0) break
                // Before, after, one further before, ...
                val j = if (d % 2 == 1) i - (d + 1) / 2 else i + d / 2
                if (j !in list.indices) continue
                tries--
                Collections.swap(list, i, j)
                if (fits(i) && fits(j)) break
                Collections.swap(list, i, j)
            }
        }
    }
}
