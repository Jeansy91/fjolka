package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Shuffle
import org.json.JSONArray
import org.json.JSONObject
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

    /** A song of a joint credit: the credit's own artist id and its single artists. */
    private fun joint(id: Long, credit: Long, vararg creditIds: Long): Track {
        val json = Harness.track(id)
        json.getJSONObject("artist").put("id", credit)
        json.put("creditIds", JSONArray(creditIds.toList()))
        return Track.from(json)!!
    }

    /** The closest two songs of each person come to each other. */
    private fun personDistances(list: List<Track>): Map<Long, Int> {
        val seen = HashMap<Long, Int>()
        val min = HashMap<Long, Int>()
        list.forEachIndexed { i, track ->
            track.persons.forEach { person -> seen.put(person, i)?.let { min.merge(person, i - it, ::minOf) } }
        }
        return min
    }

    @Test
    fun creditIdsAreReadFromTheJson() {
        val plain = track(1, 4)
        assertEquals(emptyList<Long>(), plain.creditIds)
        assertEquals(listOf(4L), plain.persons)
        val joint = joint(2, 4, 1, -2, 4)
        assertEquals(listOf(1L, -2L, 4L), joint.creditIds)
        assertEquals(listOf(4L, 1L, -2L), joint.persons)
        // Stored and rebuilt songs keep them.
        assertEquals(joint.creditIds, Track.from(JSONObject(joint.json.toString()))!!.creditIds)
        assertEquals(joint.creditIds, joint.withRating(liked = true, disliked = false).creditIds)
    }

    @Test
    fun jointCreditsKeepTheirPersonsTheGapApart() {
        // Artist 1 solo and on three joint credits, among many others.
        val list = songs(3, *IntArray(40) { 2 }) + listOf(joint(201, 101, 1, 2), joint(202, 102, 1, -3), joint(203, 103, 1, -4, -5))
        repeat(1000) { seed ->
            val mixed = Shuffle.of(list, random = Random(seed)) { it }
            assertEquals(list.map { it.id }.sorted(), mixed.map { it.id }.sorted())
            val min = personDistances(mixed).values.min()
            assertTrue("seed $seed: $min", min >= Shuffle.ARTIST_GAP)
        }
    }

    @Test
    fun aGuestSharedBetweenArtistsKeepsTheGap() {
        val list = songs(6, 6, 6, *IntArray(30) { 2 }) + listOf(joint(201, 101, 1, -1), joint(202, 102, 2, -1), joint(203, 103, 3, -1))
        repeat(1000) { seed ->
            val mixed = Shuffle.of(list, random = Random(seed)) { it }
            assertEquals(list.map { it.id }.sorted(), mixed.map { it.id }.sorted())
            val min = personDistances(mixed).values.min()
            assertTrue("seed $seed: $min", min >= Shuffle.ARTIST_GAP)
        }
    }

    @Test
    fun aPersonOnMostOfTheListLeavesEverySongOnce() {
        val list = songs(10, 1, 1) + List(30) { joint(201L + it, 101L + it % 5, 1, 2L + it % 3, -1) }
        repeat(200) { seed ->
            val mixed = Shuffle.of(list, after = listOf(list.last()), random = Random(seed)) { it }
            assertEquals(list.map { it.id }.sorted(), mixed.map { it.id }.sorted())
        }
    }

    @Test
    fun jointCreditsBeforeTheListCountForTheGap() {
        val list = songs(2, 2, *IntArray(20) { 1 }) + joint(201, 101, -1, -2)
        val before = listOf(joint(301, 110, 1, -1), joint(302, 111, 2, -2))
        repeat(200) { seed ->
            val all = before + Shuffle.of(list, after = before, random = Random(seed)) { it }
            val min = personDistances(all).values.min()
            assertTrue("seed $seed: $min", min >= Shuffle.ARTIST_GAP)
        }
    }

    @Test
    fun withoutCreditIdsTheOrderIsWhatItWas() {
        val list = songs(5, 3, 2, 1, 1, 1)
        // Taken from the order before joint credits were known.
        val golden = listOf(9L, 5, 6, 3, 13, 4, 7, 10, 1, 11, 8, 2, 12)
        assertEquals(golden, Shuffle.of(list, after = listOf(list[0]), random = Random(7)) { it }.map { it.id })
    }
}
