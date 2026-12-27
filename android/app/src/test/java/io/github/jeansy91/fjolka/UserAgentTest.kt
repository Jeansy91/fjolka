package io.github.jeansy91.fjolka

import io.github.jeansy91.fjolka.ui.userAgentSuffix
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class UserAgentTest {
    @Test
    fun namesTheModelSafelyForAHeader() {
        assertEquals("FjolkaApp/0.1 Model/Pixel%2011", userAgentSuffix("Pixel 11"))
        assertEquals("FjolkaApp/0.1", userAgentSuffix(""))
        assertEquals("FjolkaApp/0.1", userAgentSuffix("  "))
        assertEquals("FjolkaApp/0.1 Model/A%2F1%20H%C3%B6r", userAgentSuffix("A/1 Hör"))
    }
}
