package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import java.util.TreeSet
import kotlin.random.Random

/**
 * The web app's shuffle (web/src/lib/shuffle.ts) without the listening history:
 * artists, and within them albums, are spread evenly instead of playing in
 * clumps, and an artist's songs are kept [ARTIST_GAP] places apart where the
 * list allows it.
 */
object Shuffle {
    /** Songs of one artist are at least this many places apart where possible. */
    const val ARTIST_GAP = 8

    private class Placed<T>(val item: T, val pos: Double)

    // An artist's songs still to be placed, its gap and where it played last.
    private class Group<T>(val number: Int, val artist: Long, val songs: ArrayDeque<Placed<T>>, val gap: Int, var last: Int?) {
        val left get() = songs.size

        // The places the remaining songs take up at the gap.
        val need get() = (left - 1) * gap + 1
        val pos get() = songs.first().pos
        fun allowed(at: Int) = last.let { it == null || at - it >= gap }
    }

    /** A new order; `after` are the songs that play before the list, oldest first: they count for the artists' distance. */
    fun <T> of(list: List<T>, after: List<Track> = emptyList(), random: Random = Random, track: (T) -> Track): List<T> {
        val groups = list.groupBy { track(it).artistId }.map { (artist, songs) ->
            val albums = songs.groupBy { track(it).albumId }.values
                .flatMap { place(it.shuffled(random), random) }.sortedBy { it.pos }.map { it.item }
            artist to ArrayDeque(if (songs.size == 1) listOf(Placed(songs[0], random.nextDouble())) else place(albums, random))
        }
        return separate(groups, after.takeLast(ARTIST_GAP - 1).map { it.artistId }, list.size)
    }

    private fun <T> place(songs: List<T>, random: Random): List<Placed<T>> {
        val offset = random.nextDouble() * 0.8
        return songs.mapIndexed { i, item -> Placed(item, (i + offset + random.nextDouble() * 0.2) / songs.size) }
    }

    // Merges by position, keeping each artist's songs its gap apart where the
    // numbers allow it: ARTIST_GAP places, less for an artist with too many songs
    // for that. An artist whose songs only just fit into what is left goes as
    // soon as it may, and one with half of what is left has to go now.
    private fun <T> separate(songs: List<Pair<Long, ArrayDeque<Placed<T>>>>, before: List<Long>, size: Int): List<T> {
        val groups = songs.mapIndexed { number, (artist, list) ->
            val i = before.lastIndexOf(artist)
            Group(number, artist, list, (size / list.size).coerceIn(2, ARTIST_GAP), if (i < 0) null else i - before.size)
        }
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
        var previous = before.lastOrNull()
        var max = byCount.size - 1
        while (out.size < size) {
            val at = out.size
            val total = size - at
            while (byCount[max].isEmpty()) max--
            due[total].forEach { if (it.left > 0 && it.need == total) urgent.add(it) }
            val big = byCount[max].first()
            // With more songs of one artist than the others can separate, it may follow itself.
            val dominated = 2 * max > total + 1
            val pick = if (2 * max > total && big.artist != previous && (!dominated || at > 0)) {
                big
            } else {
                urgent.filter { it.allowed(at) }.minWithOrNull(compareByDescending<Group<T>> { it.need }.thenBy { it.pos })
                    // The next by position among those far enough back.
                    ?: byPos.firstOrNull { it.allowed(at) || (dominated && at > 0 && it === big) }
                    // None: the one closest to its gap, not the same again if that can be helped.
                    ?: byPos.minWith(
                        compareBy<Group<T>> { (if (it.artist == previous) ARTIST_GAP else 0) + it.gap - (at - it.last!!) }
                            .thenByDescending { it.need },
                    )
            }
            byCount[pick.left].remove(pick)
            byPos.remove(pick)
            urgent.remove(pick)
            out.add(pick.songs.removeFirst().item)
            previous = pick.artist
            pick.last = at
            add(pick, total - 1)
        }
        return out
    }
}
