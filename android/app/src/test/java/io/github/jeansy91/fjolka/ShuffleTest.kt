package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Shuffle
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import kotlin.random.Random

@RunWith(RobolectricTestRunner::class)
class ShuffleTest {
    private fun track(id: Long, artist: Long): Track {
        val json = Harness.track(id)
        json.getJSONObject("artist").put("id", artist)
        return Track.from(json)!!
    }

    @Test
    fun everySongOnceAndNoArtistTwiceInARow() {
        // Half of the songs are by one artist: only strict alternation parts them.
        val songs = (1L..20L).map { track(it, if (it <= 10) 1 else 2 + it % 3) }
        repeat(50) { seed ->
            val mixed = Shuffle.of(songs, after = listOf(track(99, 1)), random = Random(seed)) { it }
            assertEquals(songs.map { it.id }, mixed.map { it.id }.sorted())
            assertEquals(0, mixed.zipWithNext().count { (a, b) -> a.artistId == b.artistId })
        }
    }

    /** The closest two songs of each artist come to each other. */
    private fun distances(list: List<Track>): Map<Long, Int> =
        list.indices.groupBy { list[it].artistId }.filterValues { it.size > 1 }
            .mapValues { (_, at) -> at.zipWithNext { a, b -> b - a }.min() }

    private fun songs(vararg counts: Int): List<Track> {
        var id = 0L
        return counts.flatMapIndexed { artist, n -> List(n) { track(++id, artist + 1L) } }
    }

    @Test
    fun artistsStayTheFullGapApart() {
        val songs = songs(*IntArray(20) { 5 })
        repeat(200) { seed ->
            val mixed = Shuffle.of(songs, random = Random(seed)) { it }
            assertEquals(songs.map { it.id }, mixed.map { it.id }.sorted())
            assertTrue("seed $seed", distances(mixed).values.min() >= Shuffle.ARTIST_GAP)
        }
    }

    @Test
    fun fewArtistsStayAsFarApartAsTheyCan() {
        val songs = songs(5, 5, 5, 5, 5)
        repeat(200) { seed -> assertTrue("seed $seed", distances(Shuffle.of(songs, random = Random(seed)) { it }).values.min() >= 4) }
    }

    @Test
    fun aDominatingArtistDoesNotLowerTheOthersGap() {
        val songs = songs(20, *IntArray(12) { 2 }, *IntArray(16) { 1 })
        repeat(200) { seed ->
            distances(Shuffle.of(songs, random = Random(seed)) { it }).forEach { (artist, distance) ->
                assertTrue("seed $seed: artist $artist at $distance", distance >= if (artist == 1L) 2 else Shuffle.ARTIST_GAP)
            }
        }
    }

    @Test
    fun theSongsBeforeTheListCountForTheGap() {
        val songs = songs(*IntArray(20) { 2 })
        val before = (1L..7L).map { track(100 + it, it) }
        repeat(100) { seed ->
            val all = before + Shuffle.of(songs, after = before, random = Random(seed)) { it }
            assertTrue("seed $seed", distances(all).values.min() >= Shuffle.ARTIST_GAP)
        }
    }
}
