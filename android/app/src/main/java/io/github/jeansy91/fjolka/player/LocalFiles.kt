package io.github.jeansy91.fjolka.player

import java.io.File

/** The songs that are on the phone, for the player. Safe on the main thread. */
interface LocalFiles {
    fun file(trackId: Long): File?

    /** The file doesn't play: load the song again. */
    fun broken(trackId: Long)

    object None : LocalFiles {
        override fun file(trackId: Long): File? = null
        override fun broken(trackId: Long) {}
    }
}
