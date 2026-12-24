package io.github.jeansy91.fjolka.player

import io.github.jeansy91.fjolka.data.Track
import kotlin.random.Random

/**
 * The web app's shuffle (web/src/lib/shuffle.ts) without the listening history:
 * artists, and within them albums, are spread evenly instead of playing in
 * clumps.
 */
object Shuffle {
    private class Placed<T>(val item: T, val pos: Double)

    /** A new order; `after` plays before the list: don't start with its artist. */
    fun <T> of(list: List<T>, after: Track? = null, random: Random = Random, track: (T) -> Track): List<T> {
        val groups = list.groupBy { track(it).artistId }.map { (artist, songs) ->
            val albums = songs.groupBy { track(it).albumId }.values
                .flatMap { place(it.shuffled(random), random) }.sortedBy { it.pos }.map { it.item }
            artist to ArrayDeque(if (songs.size == 1) listOf(Placed(songs[0], random.nextDouble())) else place(albums, random))
        }
        return separate(groups, after?.artistId, list.size)
    }

    private fun <T> place(songs: List<T>, random: Random): List<Placed<T>> {
        val offset = random.nextDouble() * 0.8
        return songs.mapIndexed { i, item -> Placed(item, (i + offset + random.nextDouble() * 0.2) / songs.size) }
    }

    // Merges by position, keeping an artist from playing twice in a row where the
    // numbers allow it: one with half of what is left has to go now.
    private fun <T> separate(groups: List<Pair<Long, ArrayDeque<Placed<T>>>>, after: Long?, size: Int): List<T> {
        val out = ArrayList<T>(size)
        var previous = after
        while (out.size < size) {
            val left = groups.filter { it.second.isNotEmpty() }
            val total = size - out.size
            val big = left.maxBy { it.second.size }
            val max = big.second.size
            val dominated = 2 * max > total + 1
            val pick = if (2 * max > total && big.first != previous && (!dominated || out.isNotEmpty())) {
                big
            } else {
                val first = left.minBy { it.second.first().pos }
                if (first.first == previous && (!dominated || out.isEmpty())) {
                    left.filter { it !== first }.minByOrNull { it.second.first().pos } ?: first
                } else {
                    first
                }
            }
            out.add(pick.second.removeFirst().item)
            previous = pick.first
        }
        return out
    }
}
