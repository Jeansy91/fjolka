@file:androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)

package io.github.jeansy91.fjolka

import androidx.media3.common.MediaItem
import androidx.media3.session.LibraryResult
import androidx.media3.session.MediaBrowser
import org.junit.Assert.assertNotEquals
import androidx.media3.session.SessionResult
import androidx.media3.session.CommandButton
import androidx.media3.session.MediaConstants
import androidx.media3.session.SessionError
import com.google.common.util.concurrent.ListenableFuture
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.Entry
import io.github.jeansy91.fjolka.player.MediaItems
import io.github.jeansy91.fjolka.service.LibraryCallback
import io.github.jeansy91.fjolka.service.PlaybackService
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.android.controller.ServiceController

/** A real MediaBrowser talking to the service, as Android Auto does. */
@RunWith(RobolectricTestRunner::class)
class LibraryTest {
    @get:Rule
    val app = Harness()

    private lateinit var service: ServiceController<PlaybackService>
    private lateinit var browser: MediaBrowser

    @Before
    fun connect() {
        val tracks = Harness.tracks(11, 12, 13)
        app.answers["/api/playlists"] = """{"items":[{"id":3,"name":"Road","own":true,"albums":[]}]}"""
        app.answers["/api/playlists/shared"] = """{"items":[]}"""
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":$tracks}"""
        app.answers["/api/search"] = """{"artists":[],"albums":[],"tracks":$tracks}"""
        service = Robolectric.buildService(PlaybackService::class.java).create()
        val session = service.get().onGetSession(trusted())!!
        browser = get(MediaBrowser.Builder(app.context, session.token).buildAsync())
    }

    private fun trusted() = androidx.media3.session.MediaSession.ControllerInfo.createTestOnlyControllerInfo(
        app.context.packageName, 0, 0, 0, 0, true, android.os.Bundle.EMPTY, false,
    )

    @After
    fun disconnect() {
        browser.release()
        app.idle()
        service.destroy()
        app.idle()
    }

    private fun <T> get(future: ListenableFuture<T>): T {
        app.await("a future") { future.isDone }
        return future.get()
    }

    private fun children(id: String): LibraryResult<com.google.common.collect.ImmutableList<MediaItem>> =
        get(browser.getChildren(id, 0, Int.MAX_VALUE, null))

    private fun ids(id: String) = children(id).value!!.map { it.mediaId }

    private fun title(id: String, item: String) = item(id, item).title.toString()

    private fun subtitle(id: String, item: String) = item(id, item).subtitle?.toString()

    private fun item(id: String, item: String) = children(id).value!!.first { it.mediaId == item }.mediaMetadata

    private fun art(id: String, item: String) = item(id, item).artworkUri.toString()

    private val covers = "content://${BuildConfig.APPLICATION_ID}.covers"

    @Test
    fun browseTree() {
        assertEquals(listOf("home", "discover", "playlists", "albums"), ids("root"))
        assertEquals(listOf("liked", "playlist/3"), ids("playlists"))
        assertEquals(
            listOf(
                null to "playlist/3/shuffle",
                "In order" to "playlist/3/track/11/0", "In order" to "playlist/3/track/12/1", "In order" to "playlist/3/track/13/2",
            ),
            groups("playlist/3"),
        )
        assertEquals("Shuffle play", title("playlist/3", "playlist/3/shuffle"))
        assertEquals("3 songs", subtitle("playlist/3", "playlist/3/shuffle"))
        assertEquals(listOf("playlist/3/track/12/1"), get(browser.getChildren("playlist/3", 2, 1, null)).value!!.map { it.mediaId })
    }

    // A play in the history; without `from`, as an older server sends it.
    private fun play(trackId: Long, from: String?, albumId: Long = 3, artistId: Long = 7): org.json.JSONObject {
        val track = Harness.track(trackId)
        track.getJSONObject("album").put("id", albumId)
        track.getJSONObject("artist").put("id", artistId)
        val play = org.json.JSONObject().put("track", track).put("startedAt", "2026-12-24T10:00:00Z")
        return if (from == null) play else play.put("context", from)
    }

    private fun history(vararg plays: org.json.JSONObject) {
        app.answers["/api/plays"] = org.json.JSONObject().put("items", org.json.JSONArray(plays.toList())).toString()
    }

    private fun groups(id: String) = children(id).value!!.map {
        it.mediaMetadata.extras?.getString(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_GROUP_TITLE) to it.mediaId
    }

    private fun mixes() {
        app.answers["/api/mixes"] = """{"items":[{"id":1,"kind":"discovery","position":0},
            {"id":2,"kind":"daily","position":2,"palette":4,"artists":[{"name":"A"},{"name":"B"}]}]}"""
        app.answers["/api/themes"] = """{"forYou":[{"id":4,"name":"Jazz"}],"mine":[{"id":5,"name":"Rock"}]}"""
    }

    private fun liked() {
        app.answers["/api/likes"] = """{"items":${Harness.tracks(11)}}"""
    }

    @Test
    fun theStartPageStartsWithWhatPlaysAtOnce() {
        mixes()
        liked()
        history(play(12, "mix:2"), play(13, "playlist:3"))
        assertEquals(
            listOf(
                "Quick start" to "mix/1", "Quick start" to "liked/shuffle", "Quick start" to "radio/track/12",
                "Your mixes" to "mix/2", "Recently played" to "playlist/3/play",
            ),
            groups("home"),
        )
        assertEquals("Shuffle", subtitle("home", "liked/shuffle"))
        assertEquals("Like Song 12", subtitle("home", "radio/track/12"))
        assertEquals("Daily mix 2", title("home", "mix/2"))
        assertEquals("A, B", subtitle("home", "mix/2"))
        assertEquals("$covers/mix/4/2/en", art("home", "mix/2"))
        assertTrue(art("home", "mix/1").endsWith("drawable/ic_tile_discovery"))

        // With a queue: going on comes first, and the radio is that of its song.
        app.hello()
        app.queue(listOf(1, 2), index = 1)
        assertEquals("resume", ids("home").first())
        assertEquals("Song 2", subtitle("home", "resume"))
        assertEquals("$covers/3/2", art("home", "resume"))
        assertEquals("Like Song 2", subtitle("home", "radio/track/2"))
    }

    @Test
    fun continuingKeepsTheQueueAndItsPlace() {
        app.hello()
        app.queue(listOf(1, 2), index = 1, position = 1.0, listenedMs = 1000)
        val keys = app.controller.entries.map { it.key }
        browser.setMediaItem(MediaItem.Builder().setMediaId("resume").build())
        browser.prepare()
        browser.play()
        app.await("playing") { app.controller.player.playWhenReady }
        assertEquals(keys, app.controller.entries.map { it.key })
        assertEquals(1, app.controller.currentIndex)
        assertTrue(app.controller.positionMs >= 1000)
        assertTrue(app.reports().isEmpty())
    }

    @Test
    fun theStartPageShowsWhatWasPlayedNewestFirstAndOnce() {
        mixes()
        liked()
        app.answers["/api/artists/99"] = """{"id":99,"name":"Seed","coverRev":0}"""
        history(
            play(18, "radio:track:18"), // the Song radio above
            play(11, "playlist:3"), play(12, "playlist:3"),
            play(13, "playlist:8"), // deleted
            play(14, "search", albumId = 5), play(15, null, albumId = 5), // both stand for the album
            play(16, "mix:2"), play(17, "liked"), // above already
            play(18, "radio:artist:99"), play(19, "radio:artist:98"), // that artist is gone
            play(21, "theme:4"), play(22, "artist:7"),
        )
        assertEquals(
            listOf("playlist/3/play", "album/5/play", "radio/artist/99", "theme/4", "artist/7"),
            groups("home").filter { it.first == "Recently played" }.map { it.second },
        )
    }

    @Test
    fun withoutHistoryOrWithAFailingRequestTheStartPageStillWorks() {
        mixes()
        history()
        assertEquals(listOf("mix/1", "mix/2"), ids("home"))
        app.answers.remove("/api/mixes")
        history(play(11, "theme:5"))
        assertEquals(listOf("radio/track/11", "theme/5"), ids("home"))
    }

    private fun station(id: Long, photo: Boolean = false, albums: Int = 2, like: String? = null) =
        """{"kind":"artist","artist":{"id":$id,"name":"Artist $id","albumCount":$albums,"coverAlbumId":${id + 100},"coverRev":1,
            "hasImage":$photo,"imageRev":5},"reason":{"code":"x"${if (like == null) "" else ",\"artistName\":\"$like\""}}}"""

    private fun stations() {
        app.answers["/api/radio/stations"] = """{"top":[${station(1, photo = true)},${station(2, albums = 1)},${station(3, albums = 0)}],
            "liked":[${station(4)}],"fresh":[${station(5, like = "Nordlys")}]}"""
    }

    @Test
    fun discoverHoldsThemesAndRadios() {
        mixes()
        stations()
        assertEquals(
            listOf(
                "Themes" to "theme/4", "Themes" to "theme/5", "New to you" to "radio/artist/5",
                "Your top artists" to "radio/artist/1", "Your top artists" to "radio/artist/2",
                "Your top artists" to "radio/artist/3", "From your likes" to "radio/artist/4",
            ),
            groups("discover"),
        )
        assertEquals("$covers/theme/0", art("discover", "theme/4"))
        assertEquals("$covers/theme/1", art("discover", "theme/5"))
        assertEquals("Similar to Nordlys", subtitle("discover", "radio/artist/5"))
        assertEquals(null, subtitle("discover", "radio/artist/1"))
        assertEquals("$covers/artist/1/5", art("discover", "radio/artist/1"))
        assertEquals("$covers/102/1", art("discover", "radio/artist/2"))
        app.answers.remove("/api/radio/stations")
        assertEquals(listOf("theme/4", "theme/5"), ids("discover"))
    }

    @Test
    fun themeRowsCarryTheirIcon() {
        mixes()
        app.answers["/api/themes"] = """{"forYou":[{"id":4,"name":"Jazz","icon":"piano"}],
            "mine":[{"id":5,"name":"Rock","icon":"unicorn"},{"id":6,"name":"Pop"}]}"""
        assertEquals("$covers/theme/0/piano", art("discover", "theme/4"))
        // Unknown here, or a server without icons: the plain tile.
        assertEquals("$covers/theme/1", art("discover", "theme/5"))
        assertEquals("$covers/theme/2", art("discover", "theme/6"))
    }

    private fun list(id: Long, own: Boolean = true, albums: Int = 0) = org.json.JSONObject()
        .put("id", id).put("name", "List $id").put("own", own).put("owner", "Mara").put("songCount", id)
        .put(
            "albums",
            org.json.JSONArray((1..albums).map { org.json.JSONObject().put("id", it).put("hasCover", true).put("coverRev", 2) }),
        )

    @Test
    fun playlistsComeInGroupsWithNothingTwice() {
        app.answers["/api/playlists"] =
            org.json.JSONObject().put("items", org.json.JSONArray((1L..6L).map { list(it, albums = it.toInt()) })).toString()
        app.answers["/api/playlists/shared"] =
            org.json.JSONObject().put("items", org.json.JSONArray(listOf(list(7, own = false), list(8, own = false)))).toString()
        app.answers["/api/likes/summary"] = """{"total":812,"withoutPlaylist":3}"""
        history(
            play(1, "playlist:2"), play(2, "playlist:7"), play(3, "album:3"), play(4, "playlist:2"),
            play(5, "liked"), play(6, "playlist:99"), play(7, "playlist:4"), play(8, "playlist:5"),
        )
        val recent = "Recently played"
        val own = "Your playlists"
        assertEquals(
            listOf(
                recent to "liked", recent to "playlist/2", recent to "playlist/7", recent to "playlist/4",
                own to "playlist/1", own to "playlist/3", own to "playlist/5", own to "playlist/6",
                "Shared playlists" to "playlist/8",
            ),
            groups("playlists"),
        )
        assertEquals("812 songs", subtitle("playlists", "liked"))
        assertEquals("1 song", subtitle("playlists", "playlist/1"))
        assertEquals("Mara", subtitle("playlists", "playlist/7"))
        assertEquals("$covers/1/2", art("playlists", "playlist/3"))
        assertEquals("$covers/collage/1/2/2/2/3/2/4/2", art("playlists", "playlist/5"))

        history()
        app.answers.remove("/api/likes/summary")
        assertEquals(own to "liked", groups("playlists").first())
        assertEquals(null, subtitle("playlists", "liked"))
    }

    private fun album(id: Long, year: Int? = null) =
        """{"id":$id,"title":"Album $id","artist":{"id":1,"name":"Artist 1"},"hasCover":true,"coverRev":1,"year":$year}"""

    @Test
    fun albumsComeInGroupsWithNothingTwice() {
        stations()
        history(*(1L..6L).map { play(it, null, albumId = if (it == 2L) 1 else it) }.toTypedArray())
        app.answers["/api/albums"] = """{"items":[${album(20)},${album(1)}]}"""
        app.answers["/api/discover/rediscover"] =
            """{"items":[{"album":${album(20)},"plays":3},{"album":${album(30)},"plays":2}]}"""
        val recent = "Recently played"
        assertEquals(
            listOf(
                recent to "album/1", recent to "album/3", recent to "album/4", recent to "album/5",
                "New in the library" to "album/20",
                "By artist" to "albums/artist/1", "By artist" to "albums/artist/2",
                "Rediscover" to "album/30",
            ),
            groups("albums"),
        )
        assertEquals("2 albums", subtitle("albums", "albums/artist/1"))
        assertEquals("1 album", subtitle("albums", "albums/artist/2"))
        assertEquals("$covers/artist/1/5", art("albums", "albums/artist/1"))
    }

    @Test
    fun anArtistsAlbumsAreNewestFirst() {
        app.answers["/api/artists/1"] = """{"id":1,"name":"Artist 1","albums":[${album(2)},${album(3, 2015)},${album(4, 2024)}]}"""
        assertEquals(listOf("album/4", "album/3", "album/2"), ids("albums/artist/1"))
        assertEquals("2024", subtitle("albums/artist/1", "album/4"))
        assertEquals(null, subtitle("albums/artist/1", "album/2"))
    }

    @Test
    fun searchResultsStartWithArtistAndAlbumTiles() {
        val artists = (1..4).joinToString(",") { """{"id":$it,"name":"A$it","hasImage":true,"imageRev":1}""" }
        val albums = (1L..7L).joinToString(",") { album(it) }
        app.answers["/api/search"] = """{"artists":[$artists],"albums":[$albums],"tracks":${Harness.tracks(11, 12, 13)}}"""
        get(browser.search("song", null))
        val found = get(browser.getSearchResult("song", 0, 100, null)).value!!
        val rows = found.map {
            val extras = it.mediaMetadata.extras!!
            Triple(
                extras.getString(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_GROUP_TITLE),
                extras.getInt(MediaConstants.EXTRAS_KEY_CONTENT_STYLE_SINGLE_ITEM),
                it.mediaId,
            )
        }
        val tiles = "Artists and albums"
        val grid = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_GRID_ITEM
        val list = MediaConstants.EXTRAS_VALUE_CONTENT_STYLE_LIST_ITEM
        assertEquals(
            (1..3).map { Triple(tiles, grid, "artist/$it") } + (1..5).map { Triple(tiles, grid, "album/$it") } +
                listOf(11 to 0, 12 to 1, 13 to 2).map { (id, at) -> Triple("Songs", list, "search/song/$id/$at") },
            rows,
        )
        assertEquals("Artist", found[0].mediaMetadata.subtitle.toString())
        assertEquals("Album · Artist 1", found[3].mediaMetadata.subtitle.toString())
        assertEquals(false, found[0].mediaMetadata.isBrowsable)
        assertEquals(true, found[3].mediaMetadata.isBrowsable)
        assertEquals("$covers/artist/1/1", found[0].mediaMetadata.artworkUri.toString())
        browser.setMediaItem(MediaItem.Builder().setMediaId("search/song/12/1").build())
        app.await("the queue") { app.controller.entries.size == 3 }
        assertEquals(1, app.controller.currentIndex)
    }

    private fun queueTitle() = browser.playlistMetadata.title?.toString()

    @Test
    fun theQueueIsNamedAfterWhatPlays() {
        app.answers["/api/playlists/3"] = """{"id":3,"name":"Road","tracks":${Harness.tracks(11)}}"""
        app.answers["/api/albums/1"] = """{"id":1,"title":"Timberline"}"""
        app.answers["/api/mixes/2"] = """{"id":2,"kind":"daily","position":2}"""
        app.hello()
        // Also for what the page started.
        app.queue(listOf(1), context = "album:1")
        app.await("the album") { queueTitle() == "Timberline" }
        app.queue(listOf(2), context = "mix:2")
        app.await("the mix") { queueTitle() == "Daily mix 2" }
        app.queue(
            listOf(3), context = "radio:track:3",
            radio = org.json.JSONObject().put("kind", "track").put("id", 3).put("label", "Lanterns"),
        )
        app.await("the radio") { queueTitle() == "Lanterns" }
        app.queue(listOf(4), context = "liked")
        app.await("the likes") { queueTitle() == "Liked songs" }
        // Gone: no name, and it plays all the same.
        app.queue(listOf(5), context = "playlist:9", play = true)
        app.await("no name") { queueTitle() == null && app.controller.player.playWhenReady }
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/play").build())
        app.await("the playlist") { queueTitle() == "Road" }
    }

    private fun carConnected(state: Int) {
        Fjolka.carConnection = { state }
        app.context.sendBroadcast(android.content.Intent("androidx.car.app.connection.action.CAR_CONNECTION_UPDATED"))
        app.idle()
    }

    @Test
    fun inTheCarDislikeComesLast() {
        app.hello()
        app.queue(listOf(1, 2))
        app.await("the buttons") { browser.mediaButtonPreferences.size == 4 }
        assertEquals(listOf("LIKE", "DISLIKE", "SHUFFLE", "RADIO"), buttons())
        carConnected(2)
        app.await("the car's order") { buttons() == listOf("LIKE", "SHUFFLE", "RADIO", "DISLIKE") }
        carConnected(0)
        app.await("the phone's order") { buttons() == listOf("LIKE", "DISLIKE", "SHUFFLE", "RADIO") }
    }

    @Test
    fun aRecentListPlaysFromItsStart() {
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/play").build())
        app.await("the queue") { app.controller.context == "playlist:3" }
        assertEquals(listOf(11L, 12L, 13L), app.controller.entries.map { it.track.id })
        assertEquals(0, app.controller.currentIndex)
    }

    @Test
    fun aLongListShowsAHundredSongsButPlaysAll() {
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":${Harness.tracks(*LongArray(150) { it + 1L })}}"""
        assertEquals(101, ids("playlist/3").size)
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/play").build())
        app.await("the queue") { app.controller.entries.size == 150 }
    }

    @Test
    fun tappingASongPlaysItsListAndThePageLearnsOfIt() {
        app.hello()
        app.queue(listOf(1), listenedMs = 5000)
        app.messages.clear()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/track/12/1").build())
        browser.prepare()
        app.await("the queue") { app.controller.context == "playlist:3" }
        app.await { app.states().any { it.has("queue") } }
        assertEquals(listOf(11L, 12L, 13L), app.controller.entries.map { it.track.id })
        assertEquals(1, app.controller.currentIndex)
        val queue = app.states().last { it.has("queue") }.getJSONObject("queue")
        assertEquals("playlist:3", queue.getString("context"))
        assertEquals(3, queue.getJSONArray("tracks").length())
        // The play that was replaced is reported by the app, not the page.
        assertEquals(1, app.reports().first().getLong("trackId"))
        app.await { browser.mediaItemCount == 3 }
    }

    @Test
    fun aSpokenRequestSearches() {
        browser.setMediaItem(
            MediaItem.Builder().setRequestMetadata(MediaItem.RequestMetadata.Builder().setSearchQuery("song").build()).build(),
        )
        app.await("the queue") { app.controller.entries.size == 3 }
        assertEquals("search", app.controller.context)
    }

    @Test
    fun signedOutSaysWhatToDo() {
        app.status = 401
        assertEquals(SessionError.ERROR_SESSION_AUTHENTICATION_EXPIRED, children("playlists").resultCode)
        app.status = 200
        app.prefs.origin = null
        assertEquals(SessionError.ERROR_SESSION_SETUP_REQUIRED, children("root").resultCode)
    }

    @Test
    fun likeAndRadioAreOffered() {
        app.await { browser.availableSessionCommands.contains(LibraryCallback.LIKE) }
        assertTrue(browser.availableSessionCommands.contains(LibraryCallback.DISLIKE))
        assertTrue(browser.availableSessionCommands.contains(LibraryCallback.RADIO))
    }

    @Test
    fun theCarDislikesAndGoesOn() {
        app.hello()
        app.queue(listOf(1, 2))
        app.await("the buttons") { browser.mediaButtonPreferences.size == 4 }
        // The system draws these for the car and the notification.
        assertTrue(browser.mediaButtonPreferences.all { it.iconResId != 0 })
        val reply = get(browser.sendCustomCommand(LibraryCallback.DISLIKE, android.os.Bundle.EMPTY))
        assertEquals(SessionResult.RESULT_SUCCESS, reply.resultCode)
        app.await("the next song") { app.controller.currentIndex == 1 }
        assertTrue(app.seen.any { it.method == "PUT" && it.path == "/api/dislikes/1" })
        app.controller.skipTo(0)
        app.await("the button") { browser.mediaButtonPreferences[1].icon == CommandButton.ICON_THUMB_DOWN_FILLED }
    }

    private fun shuffle() {
        val reply = get(browser.sendCustomCommand(LibraryCallback.SHUFFLE, android.os.Bundle.EMPTY))
        assertEquals(SessionResult.RESULT_SUCCESS, reply.resultCode)
    }

    private fun queued() = app.controller.entries.map { it.track.id }

    private fun buttons() = browser.mediaButtonPreferences.map { it.sessionCommand!!.customAction.substringAfterLast('.') }

    private fun longList() {
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":${Harness.tracks(*LongArray(30) { it + 1L })}}"""
    }

    @Test
    fun shuffleMixesWhatComesAndGoesBack() {
        longList()
        app.hello()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/track/5/4").build())
        app.await("the queue") { app.controller.entries.size == 30 && browser.mediaButtonPreferences.size == 4 }
        assertEquals(listOf("LIKE", "DISLIKE", "SHUFFLE", "RADIO"), buttons())
        val playing = app.controller.current!!.key
        shuffle()
        assertEquals((1L..5L).toList(), queued().take(5))
        assertNotEquals((1L..30L).toList(), queued())
        assertEquals((1L..30L).toList(), queued().sorted())
        assertEquals(playing, app.controller.current!!.key)
        assertEquals(30, app.state().getJSONObject("queue").getJSONArray("original").length())
        app.await("the button") { browser.mediaButtonPreferences[2].icon == CommandButton.ICON_SHUFFLE_ON }
        // It is kept on disk.
        app.restart()
        assertEquals(true, app.controller.shuffled)
        app.controller.toggleShuffle()
        assertEquals((1L..30L).toList(), queued())
        assertEquals(4, app.controller.currentIndex)
        // A page that opens now learns that nothing is shuffled.
        app.messages.clear()
        app.hello()
        assertEquals(true, app.states().first().getJSONObject("queue").isNull("original"))
    }

    @Test
    fun theShuffleRowCanBeSwitchedOff() {
        longList()
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/shuffle").build())
        app.await("the queue") { app.controller.entries.size == 30 && app.controller.shuffled }
        val first = app.controller.current!!.track.id
        app.controller.toggleShuffle()
        assertEquals((1L..30L).toList(), queued())
        assertEquals(first, app.controller.current!!.track.id)
    }

    @Test
    fun aRadioHasNoShuffle() {
        app.hello()
        app.queue(listOf(1, 2, 3), radio = org.json.JSONObject().put("kind", "track").put("id", 1).put("label", "x"))
        app.await("the buttons") { browser.mediaItemCount == 3 }
        app.idle()
        assertEquals(listOf("LIKE", "DISLIKE", "RADIO"), buttons())
        app.controller.toggleShuffle()
        assertEquals(listOf(1L, 2L, 3L), queued())
    }

    private fun discovery() {
        app.answers["/api/mixes"] = """{"items":[{"id":2,"kind":"discovery","position":0}]}"""
        app.answers["/api/mixes/2"] = """{"id":2,"tracks":[{"track":${Harness.track(21)}},{"track":${Harness.track(22)}}]}"""
    }

    @Test
    fun playWithNothingStoredStartsTheDiscoveryMix() {
        discovery()
        browser.play()
        app.await("the mix") { app.controller.player.playWhenReady && queued() == listOf(21L, 22L) }
    }

    @Test
    fun aSearchForNothingWithNothingStoredStartsTheDiscoveryMix() {
        discovery()
        browser.setMediaItem(
            MediaItem.Builder()
                .setRequestMetadata(MediaItem.RequestMetadata.Builder().setSearchQuery("").build())
                .build(),
        )
        app.await("the mix") { queued() == listOf(21L, 22L) }
    }

    // A headset or the car's button when the app wasn't running: MediaButtonReceiver starts the service with it.
    @Test
    fun thePlayButtonWithNothingStoredStartsTheDiscoveryMixInTheForeground() {
        discovery()
        val intent = android.content.Intent(android.content.Intent.ACTION_MEDIA_BUTTON)
            .setClass(app.context, PlaybackService::class.java)
            .putExtra(
                android.content.Intent.EXTRA_KEY_EVENT,
                android.view.KeyEvent(android.view.KeyEvent.ACTION_DOWN, android.view.KeyEvent.KEYCODE_MEDIA_PLAY),
            )
        service.get().onStartCommand(intent, 0, 1)
        app.await("the mix") { app.controller.player.playWhenReady && queued() == listOf(21L, 22L) }
        assertNotEquals(0, org.robolectric.Shadows.shadowOf(service.get()).lastForegroundNotificationId)
    }

    private fun playFirstOfThePlaylist() {
        browser.setMediaItem(MediaItem.Builder().setMediaId("playlist/3/track/11/0").build())
        browser.prepare()
        browser.play()
        app.await("playing") { browser.currentMediaItem?.mediaMetadata?.title == "Song 11" }
    }

    private fun itemOf(id: String) = get(browser.getItem(id))

    private val links = listOf(MediaItems.SUBTITLE_LINK, MediaItems.DESCRIPTION_LINK)
    private val icons = listOf(MediaItems.FORMAT_ICON_LARGE, MediaItems.FORMAT_ICON_SMALL)

    @Test
    fun theSongThatPlaysLinksToItsArtistAndAlbum() {
        app.answers["/api/artists/7"] = """{"id":7,"name":"Artist","albumCount":2,"albums":[${album(3, 2015)},${album(4, 2024)}]}"""
        app.answers["/api/albums/3"] = """{"id":3,"title":"Album","artist":{"id":7,"name":"Artist"},"hasCover":true,"coverRev":2,
            "tracks":${Harness.tracks(11, 12)}}"""
        playFirstOfThePlaylist()
        val playing = browser.currentMediaItem!!.mediaMetadata
        assertEquals("Artist · Album", playing.subtitle.toString())
        assertEquals("Artist", playing.artist.toString())
        assertEquals("Album", playing.description.toString())
        assertEquals(listOf("albums/artist/7", "album/3"), links.map { playing.extras?.getString(it) })

        val artist = itemOf("albums/artist/7").value!!.mediaMetadata
        assertEquals("Artist", artist.title.toString())
        assertEquals("2 albums", artist.subtitle.toString())
        assertEquals(listOf("album/4", "album/3"), ids("albums/artist/7"))
        val album = itemOf("album/3").value!!.mediaMetadata
        assertEquals("Album", album.title.toString())
        assertEquals("Artist", album.subtitle.toString())
        assertEquals("$covers/3/2", album.artworkUri.toString())
        assertEquals("album/3/shuffle", ids("album/3").first())

        // What Android Auto reads.
        app.await("the legacy metadata") { published()?.getString(MediaItems.DESCRIPTION_LINK) != null }
        val legacy = published()!!
        assertEquals("album/3", legacy.getString(MediaItems.DESCRIPTION_LINK))
        assertEquals("albums/artist/7", legacy.getString(MediaItems.SUBTITLE_LINK))
        assertEquals("Album", legacy.getString("android.media.metadata.DISPLAY_DESCRIPTION"))
        assertEquals("Artist · Album", legacy.getString("android.media.metadata.DISPLAY_SUBTITLE"))
        assertEquals("Artist", legacy.getString("android.media.metadata.ARTIST"))
        // Hosts read the subtitle only beside a display title, else the artist.
        assertEquals(legacy.getString("android.media.metadata.TITLE"), legacy.getString("android.media.metadata.DISPLAY_TITLE"))
    }

    // The metadata the framework session was given; Robolectric can't read it back from there.
    private fun published(): androidx.media3.session.legacy.MediaMetadataCompat? {
        fun Any.field(name: String): Any? =
            generateSequence<Class<*>>(javaClass) { it.superclass }.flatMap { it.declaredFields.asSequence() }
                .first { it.name == name }.also { it.isAccessible = true }.get(this)
        var found: Any? = service.get().onGetSession(trusted())
        for (name in listOf("impl", "sessionLegacyStub", "sessionCompat", "impl", "metadata")) found = found?.field(name)
        return found as androidx.media3.session.legacy.MediaMetadataCompat?
    }

    @Test
    fun anArtistWithoutAlbumsHasOneRowWithTheirSongs() {
        app.answers["/api/artists/7"] = """{"id":7,"name":"Guest","albumCount":0,"albums":[],"trackCount":3}"""
        app.answers["/api/artists/7/tracks"] = """{"items":${Harness.tracks(11, 12, 13)}}"""
        assertEquals(listOf("artist/7"), ids("albums/artist/7"))
        assertEquals("Guest", title("albums/artist/7", "artist/7"))
        assertEquals("3 songs", subtitle("albums/artist/7", "artist/7"))
        assertEquals(null, itemOf("albums/artist/7").value!!.mediaMetadata.subtitle)
    }

    @Test
    fun onlySomeIdsAreItemsOfTheirOwn() {
        assertEquals("playlists", itemOf("playlists").value!!.mediaId)
        assertEquals(SessionError.ERROR_NOT_SUPPORTED, itemOf("playlist/3").resultCode)
        assertEquals(SessionError.ERROR_NOT_SUPPORTED, itemOf("album/3/shuffle").resultCode)
        assertEquals(SessionError.ERROR_IO, itemOf("album/99").resultCode)
        app.prefs.origin = null
        assertEquals("home", itemOf("home").value!!.mediaId)
        assertEquals("root", itemOf("root").value!!.mediaId)
    }

    @Test
    fun browseRowsHaveNoLinksAndNoMark() {
        app.answers["/api/playlists/3"] = """{"id":3,"tracks":[${Harness.track(11, "flac").put("lossless", true)}]}"""
        val row = item("playlist/3", "playlist/3/track/11/0")
        assertEquals(null, row.description)
        (links + icons).forEach { assertEquals(null, row.extras?.getString(it)) }
    }

    private fun line(entry: Entry) = MediaItems.of(app.context, entry).mediaMetadata.subtitle.toString()

    private fun flac(album: String = "Album") = Harness.track(11, "flac").put("lossless", true)
        .also { it.getJSONObject("album").put("name", album) }
        .let { Track.from(it)!! }

    @Test
    fun theLineUnderTheTitleNamesArtistAlbumAndLossless() {
        app.hello()
        val item = MediaItems.of(app.context, app.controller.build(0, flac())).mediaMetadata
        assertEquals("Artist · Album · Lossless", item.subtitle.toString())
        assertEquals("Artist", item.artist.toString())
        assertEquals("Artist · Album", line(app.controller.build(0, Track.from(Harness.track(12, "mp3"))!!)))
        assertEquals("Artist · Lossless", line(app.controller.build(0, flac(album = " "))))
        app.hello(quality = "high", transcode = true)
        assertEquals("Artist · Album", line(app.controller.build(0, flac())))
    }

    @Test
    fun aCarWithAndroidBuiltInGetsThePlainArtist() {
        org.robolectric.Shadows.shadowOf(app.context.packageManager)
            .setSystemFeature(android.content.pm.PackageManager.FEATURE_AUTOMOTIVE, true)
        app.hello()
        val item = MediaItems.of(app.context, app.controller.build(0, flac())).mediaMetadata
        assertEquals("Artist", item.subtitle.toString())
        assertEquals(null, item.displayTitle)
        assertEquals("Album", item.description.toString())
    }

    @Test
    fun onlyALosslessStreamIsMarked() {
        val lossless = Track.from(Harness.track(11, "flac").put("lossless", true))!!
        fun marks(entry: Entry) = MediaItems.of(app.context, entry).mediaMetadata.extras!!.let { extras -> icons.map(extras::getString) }
        val marked = listOf("large", "small").map { "android.resource://${BuildConfig.APPLICATION_ID}/drawable/ic_lossless_$it" }
        val none = listOf(null, null)

        app.hello()
        assertEquals(marked, marks(app.controller.build(0, lossless)))
        assertEquals(none, marks(app.controller.build(0, Track.from(Harness.track(12, "mp3"))!!)))
        app.hello(quality = "high", transcode = true)
        assertEquals(none, marks(app.controller.build(0, lossless)))
        // Downloads are not marked as transcoded, the file tells.
        assertEquals(marked, marks(Entry(0, lossless, "file:///songs/11-a.flac", transcoded = false, local = true)))
        assertEquals(none, marks(Entry(0, lossless, "file:///songs/11-b.opus", transcoded = false, local = true)))
    }
}

