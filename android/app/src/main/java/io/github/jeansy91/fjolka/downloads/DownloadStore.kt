package io.github.jeansy91.fjolka.downloads

import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import androidx.core.database.sqlite.transaction
import androidx.core.util.AtomicFile
import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.player.LocalFiles
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList

/**
 * What is downloaded, for every server and person: the rows in SQLite, the
 * files and the server's (big) answers beside them, all under `dir`. One
 * owner is selected; its songs with a file are known in memory.
 */
class DownloadStore(context: Context, private val dir: File) : LocalFiles {
    private val helper = Helper(context, File(dir.apply { mkdirs() }, "downloads.db").path)
    private val db: SQLiteDatabase get() = helper.writableDatabase

    /** The selected owner; 0 if there is none. */
    @Volatile
    var owner = 0L
        private set
    private var server: String? = null
    private var user = 0L

    @Volatile
    private var files: Map<Long, File> = emptyMap()

    /** Grows with every change of the content. */
    @Volatile
    var generation = 0L
        private set

    /** Told, on any thread, when the files of the selected owner changed. */
    val onFiles = CopyOnWriteArrayList<() -> Unit>()

    private fun ownerDir(owner: Long) = File(dir, "o$owner")
    fun audioDir(owner: Long) = File(ownerDir(owner), "audio").apply { mkdirs() }
    fun coverDir(owner: Long) = File(ownerDir(owner), "covers").apply { mkdirs() }

    override fun file(trackId: Long): File? {
        val file = files[trackId] ?: return null
        return if (file.isFile) file else gone(trackId)
    }

    // Looked at again under the lock: a newer file may just have taken its place.
    @Synchronized
    private fun gone(trackId: Long): File? {
        val file = files[trackId] ?: return null
        if (file.isFile) return file
        broken(trackId)
        return null
    }

    /** The IDs of the songs on the phone. */
    fun tracksOnPhone(): Set<Long> = files.keys

    @Synchronized
    override fun broken(trackId: Long) {
        if (owner == 0L) return
        files = files - trackId
        db.execSQL(
            "UPDATE songs SET file = NULL, size = 0, state = ${SongRow.WANTED}, fails = 0, broken = broken + 1 " +
                "WHERE oid = ? AND track = ?",
            arrayOf<Any>(owner, trackId),
        )
        changed()
    }

    @Synchronized
    fun select(server: String?, user: Long) {
        this.server = server
        this.user = user
        val found = if (server == null || user == 0L) 0L else find(server, user)
        if (found == owner) return
        owner = found
        changed()
    }

    private fun find(server: String, user: Long): Long =
        db.rawQuery("SELECT oid FROM owners WHERE server = ? AND user = ?", arrayOf(server, user.toString()))
            .use { if (it.moveToFirst()) it.getLong(0) else 0L }

    /** The selected person's owner row, made if there is none yet; 0 if nobody is selected. */
    @Synchronized
    fun ensureOwner(): Long {
        val at = server
        if (owner != 0L || at == null || user == 0L) return owner
        owner = db.insertOrThrow("owners", null, ContentValues().apply { put("server", at); put("user", user) })
        return owner
    }

    /** The server now says who it is: what was kept under its address moves there. */
    @Synchronized
    fun rename(from: String, to: String) {
        if (from == to) return
        db.execSQL("UPDATE OR IGNORE owners SET server = ? WHERE server = ?", arrayOf(to, from))
        select(server.takeIf { it != from } ?: to, user)
    }

    @Synchronized
    fun add(owner: Long, key: CollectionKey): Boolean {
        if (collection(owner, key) != null) return false
        db.insertOrThrow(
            "collections", null,
            ContentValues().apply {
                put("oid", owner)
                put("kind", key.kind)
                put("id", key.id)
                put("added", System.currentTimeMillis())
            },
        )
        changed()
        return true
    }

    @Synchronized
    fun remove(owner: Long, key: CollectionKey) {
        db.transaction {
            delete("links", WHERE_COLLECTION, args(owner, key))
            delete("collections", WHERE_COLLECTION, args(owner, key))
            orphans(owner)
        }
        detailFile(owner, key).delete()
        changed()
    }

    @Synchronized
    fun setGone(owner: Long, key: CollectionKey) {
        db.execSQL(
            "UPDATE collections SET gone = 1, synced = 1 WHERE oid = ? AND kind = ? AND id = ?",
            arrayOf<Any>(owner, key.kind, key.id),
        )
        changed()
    }

    /** Takes over what the server says a collection holds. Nothing happens if it was removed meanwhile. */
    @Synchronized
    fun apply(owner: Long, key: CollectionKey, title: String, subtitle: String, tracks: List<Track>, detail: JSONObject) {
        if (collection(owner, key) == null) return
        write(detailFile(owner, key), detail.toString())
        val albums = JSONArray()
        tracks.filter { it.hasCover }.distinctBy { it.albumId }.take(4).forEach {
            albums.put(JSONObject().put("id", it.albumId).put("hasCover", true).put("coverRev", it.coverRev))
        }
        db.transaction {
            delete("links", WHERE_COLLECTION, args(owner, key))
            tracks.forEachIndexed { position, track ->
                insertOrThrow(
                    "links", null,
                    ContentValues().apply {
                        put("oid", owner)
                        put("kind", key.kind)
                        put("id", key.id)
                        put("pos", position)
                        put("track", track.id)
                    },
                )
                keep(owner, track)
            }
            orphans(owner)
            update(
                "collections",
                ContentValues().apply {
                    put("title", title)
                    put("subtitle", subtitle)
                    put("albums", albums.toString())
                    put("synced", 1)
                    put("gone", 0)
                },
                WHERE_COLLECTION, args(owner, key),
            )
        }
        changed()
    }

    private fun SQLiteDatabase.keep(owner: Long, track: Track) {
        val signature = SongRow.signature(track)
        val values = ContentValues().apply {
            put("json", track.json.toString())
            put("signature", signature)
        }
        val at = arrayOf(owner.toString(), track.id.toString())
        val known = rawQuery("SELECT signature FROM songs WHERE oid = ? AND track = ?", at)
            .use { if (it.moveToFirst()) it.getString(0) else null }
        if (known == null) {
            values.put("oid", owner)
            values.put("track", track.id)
            insertOrThrow("songs", null, values)
            return
        }
        // The library replaced the file: load it again; the old one plays until then.
        if (known != signature) {
            values.put("state", SongRow.WANTED)
            values.put("fails", 0)
            values.put("broken", 0)
        }
        update("songs", values, "oid = ? AND track = ?", at)
    }

    private fun SQLiteDatabase.orphans(owner: Long) {
        execSQL(
            "DELETE FROM songs WHERE oid = ? AND track NOT IN (SELECT track FROM links WHERE oid = ?)",
            arrayOf<Any>(owner, owner),
        )
    }

    @Synchronized
    fun collections(owner: Long): List<CollectionRow> = db.rawQuery(
        "SELECT kind, id, title, subtitle, albums, synced, gone FROM collections WHERE oid = ? ORDER BY added, rowid",
        arrayOf(owner.toString()),
    ).use { c ->
        c.map {
            CollectionRow(
                CollectionKey(getString(0), getLong(1)), getString(2), getString(3), getString(4),
                getInt(5) != 0, getInt(6) != 0,
            )
        }
    }

    fun collection(owner: Long, key: CollectionKey): CollectionRow? = collections(owner).firstOrNull { it.key == key }

    /** The songs of each collection, in its order. */
    @Synchronized
    fun links(owner: Long): Map<CollectionKey, List<Long>> {
        val links = LinkedHashMap<CollectionKey, MutableList<Long>>()
        db.rawQuery("SELECT kind, id, track FROM links WHERE oid = ? ORDER BY kind, id, pos", arrayOf(owner.toString()))
            .use { c ->
                while (c.moveToNext()) links.getOrPut(CollectionKey(c.getString(0), c.getLong(1))) { mutableListOf() }.add(c.getLong(2))
            }
        return links
    }

    /** In the order they were first wanted. */
    @Synchronized
    fun songs(owner: Long): List<SongRow> = db.rawQuery(
        "SELECT track, json, file, size, state, fails, broken, signature FROM songs WHERE oid = ? ORDER BY rowid",
        arrayOf(owner.toString()),
    ).use { c ->
        c.map {
            SongRow(getLong(0), getString(1), getString(2), getLong(3), getInt(4), getInt(5), getInt(6), getString(7))
        }
    }

    fun pending(owner: Long): List<SongRow> = songs(owner).filter { it.state == SongRow.WANTED }

    fun song(owner: Long, track: Long): SongRow? = songs(owner).firstOrNull { it.track == track }

    /**
     * Takes the finished `part` as the song's file. False, and the part is
     * gone, if nobody wants it any more.
     */
    @Synchronized
    fun finished(owner: Long, song: SongRow, part: File, name: String): Boolean {
        val target = File(audioDir(owner), name)
        val values = ContentValues().apply {
            put("file", name)
            put("size", part.length())
            put("state", SongRow.DONE)
            put("fails", 0)
        }
        val taken = part.renameTo(target) && db.update(
            "songs", values, "oid = ? AND track = ? AND signature = ?",
            arrayOf(owner.toString(), song.track.toString(), song.signature),
        ) > 0
        if (!taken) {
            part.delete()
            target.delete()
        }
        changed()
        return taken
    }

    /** One more failed try; after the last one the song waits for `retry`. */
    @Synchronized
    fun failed(owner: Long, track: Long, forGood: Boolean = false): Int {
        val tries = if (forGood) SongRow.TRIES else 1
        db.execSQL(
            "UPDATE songs SET fails = fails + $tries, " +
                "state = CASE WHEN fails + $tries >= ${SongRow.TRIES} THEN ${SongRow.FAILED} ELSE state END " +
                "WHERE oid = ? AND track = ?",
            arrayOf<Any>(owner, track),
        )
        changed()
        return song(owner, track)?.fails ?: SongRow.TRIES
    }

    @Synchronized
    fun retry(owner: Long) {
        db.execSQL(
            "UPDATE songs SET fails = 0, state = ${SongRow.WANTED} WHERE oid = ? AND state = ${SongRow.FAILED}",
            arrayOf<Any>(owner),
        )
        changed()
    }

    /** Delete everything of one owner. */
    @Synchronized
    fun clear(owner: Long) {
        db.transaction {
            for (table in listOf("links", "songs", "collections")) delete(table, "oid = ?", arrayOf(owner.toString()))
        }
        File(ownerDir(owner), "collections").deleteRecursively()
        File(ownerDir(owner), "history.json").delete()
        changed()
    }

    @Synchronized
    fun clearOthers(owner: Long) {
        val others = db.rawQuery("SELECT oid FROM owners WHERE oid <> ?", arrayOf(owner.toString()))
            .use { c -> c.map { getLong(0) } }
        others.forEach {
            clear(it)
            db.delete("owners", "oid = ?", arrayOf(it.toString()))
            ownerDir(it).deleteRecursively()
        }
    }

    @Synchronized
    fun otherBytes(owner: Long): Long =
        db.rawQuery("SELECT coalesce(sum(size), 0) FROM songs WHERE oid <> ?", arrayOf(owner.toString()))
            .use { if (it.moveToFirst()) it.getLong(0) else 0L }

    /** Delete the files nothing refers to any more, but never `pinned`: it is playing. */
    @Synchronized
    fun sweep(owner: Long, pinned: File?) {
        if (owner == 0L) return
        val songs = songs(owner)
        val used = songs.mapNotNullTo(HashSet()) { it.file }
        val wanted = songs.filter { it.state == SongRow.WANTED }.mapTo(HashSet()) { it.track.toString() }
        audioDir(owner).listFiles()?.forEach {
            val partial = it.name.endsWith(".part") || it.name.endsWith(".note")
            val needed = if (partial) it.name.substringBefore('.') in wanted else it.name in used
            if (!needed && it != pinned) it.delete()
        }
        val albums = songs.mapNotNull { SongRow.track(it.json) }.associate { it.albumId to it.coverRev }
        val covers = coverDir(owner).listFiles().orEmpty()
        val names = covers.mapTo(HashSet()) { it.name }
        covers.forEach {
            val album = it.name.substringBefore('-').toLongOrNull()
            val rev = albums[album]
            // An old cover stays until the new one is there.
            if (rev == null || it.name != "$album-$rev" && "$album-$rev" in names) it.delete()
        }
    }

    /** The stored cover of an album of the selected owner, of that revision if there is one. */
    fun cover(albumId: Long, rev: Long?): File? {
        val at = owner.takeIf { it != 0L } ?: return null
        val folder = coverDir(at)
        if (rev != null) File(folder, "$albumId-$rev").takeIf { it.isFile }?.let { return it }
        return folder.listFiles()?.firstOrNull { it.name.startsWith("$albumId-") && !it.name.endsWith(".part") }
    }

    private fun detailFile(owner: Long, key: CollectionKey) =
        File(ownerDir(owner), "collections/${key.kind}-${key.id}.json")

    /** The server's last answer for a collection. */
    fun detail(owner: Long, key: CollectionKey): JSONObject? = read(detailFile(owner, key))

    fun history(owner: Long): JSONObject? = read(File(ownerDir(owner), "history.json"))

    @Synchronized
    fun setHistory(owner: Long, history: JSONObject) {
        write(File(ownerDir(owner), "history.json"), history.toString())
        generation++
    }

    // Without AtomicFile: reading with it would disturb a write on another thread.
    private fun read(file: File): JSONObject? = try {
        JSONObject(file.readText())
    } catch (_: Exception) {
        null
    }

    private fun write(file: File, text: String) {
        file.parentFile?.mkdirs()
        val atomic = AtomicFile(file)
        var out: java.io.FileOutputStream? = null
        try {
            out = atomic.startWrite()
            out.write(text.toByteArray())
            atomic.finishWrite(out)
        } catch (_: IOException) {
            atomic.failWrite(out)
        }
    }

    // Called while synchronized.
    private fun changed() {
        generation++
        val at = owner
        val next = if (at == 0L) {
            emptyMap()
        } else {
            val folder = File(ownerDir(at), "audio")
            db.rawQuery("SELECT track, file FROM songs WHERE oid = ? AND file IS NOT NULL ORDER BY rowid", arrayOf(at.toString()))
                .use { c -> c.map { getLong(0) to File(folder, getString(1)) } }.toMap()
        }
        if (next == files) return
        files = next
        onFiles.forEach { it() }
    }

    fun close() = helper.close()

    private fun args(owner: Long, key: CollectionKey) = arrayOf(owner.toString(), key.kind, key.id.toString())

    private fun <T> Cursor.map(row: Cursor.() -> T): List<T> = buildList { while (moveToNext()) add(row()) }

    private class Helper(context: Context, path: String) : SQLiteOpenHelper(context, path, null, 1) {
        override fun onCreate(db: SQLiteDatabase) {
            db.execSQL("CREATE TABLE owners (oid INTEGER PRIMARY KEY, server TEXT NOT NULL, user INTEGER NOT NULL, UNIQUE (server, user))")
            db.execSQL(
                "CREATE TABLE collections (oid INTEGER NOT NULL, kind TEXT NOT NULL, id INTEGER NOT NULL, " +
                    "title TEXT NOT NULL DEFAULT '', subtitle TEXT NOT NULL DEFAULT '', albums TEXT NOT NULL DEFAULT '[]', " +
                    "synced INTEGER NOT NULL DEFAULT 0, gone INTEGER NOT NULL DEFAULT 0, added INTEGER NOT NULL, " +
                    "PRIMARY KEY (oid, kind, id))",
            )
            db.execSQL(
                "CREATE TABLE songs (oid INTEGER NOT NULL, track INTEGER NOT NULL, json TEXT NOT NULL, file TEXT, " +
                    "size INTEGER NOT NULL DEFAULT 0, state INTEGER NOT NULL DEFAULT 0, fails INTEGER NOT NULL DEFAULT 0, " +
                    "broken INTEGER NOT NULL DEFAULT 0, signature TEXT NOT NULL, UNIQUE (oid, track))",
            )
            db.execSQL(
                "CREATE TABLE links (oid INTEGER NOT NULL, kind TEXT NOT NULL, id INTEGER NOT NULL, pos INTEGER NOT NULL, " +
                    "track INTEGER NOT NULL, PRIMARY KEY (oid, kind, id, pos))",
            )
        }

        override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {}
    }

    private companion object {
        const val WHERE_COLLECTION = "oid = ? AND kind = ? AND id = ?"
    }
}
