package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Shuffle
import org.junit.Assert.assertEquals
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
            val mixed = Shuffle.of(songs, after = track(99, 1), random = Random(seed)) { it }
            assertEquals(songs.map { it.id }, mixed.map { it.id }.sorted())
            assertEquals(0, mixed.zipWithNext().count { (a, b) -> a.artistId == b.artistId })
        }
    }
}
