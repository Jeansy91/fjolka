package io.github.jeansy91.fjolka.offline

import io.github.jeansy91.fjolka.data.Track
import io.github.jeansy91.fjolka.net.Fallback
import org.json.JSONObject

/** The car's browse tree from the downloads, when the server can't be asked. */
class CarFallback(private val reach: Reach, private val server: OfflineServer) : Fallback {
    override val unreachable get() = reach.unreachable
    override fun failed() = reach.failed()
    override fun get(path: String): JSONObject? = server.get(path)
    override fun newest(): Pair<List<Track>, String>? = server.newest()
}
