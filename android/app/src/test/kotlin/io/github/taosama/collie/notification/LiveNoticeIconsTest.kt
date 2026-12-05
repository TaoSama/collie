package io.github.taosama.collie.notification

import android.app.Application
import android.graphics.Color
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.Icon
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], manifest = Config.NONE, application = Application::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class LiveNoticeIconsTest {
    @Test
    fun eachStateDrawsADistinctWhiteAlphaMask() {
        val states = listOf(
            LiveNoticeIcons.attention(),
            LiveNoticeIcons.progress(3, 5),
            LiveNoticeIcons.longTask(),
            LiveNoticeIcons.running(),
            LiveNoticeIcons.stale(),
        ).map { it.pixels() }

        states.forEach { pixels ->
            assertTrue(pixels.any { Color.alpha(it) == 255 })
            assertTrue(pixels.any { Color.alpha(it) == 0 })
            assertTrue(pixels.all { pixel ->
                Color.alpha(pixel) == 0 ||
                    (Color.red(pixel) == 255 && Color.green(pixel) == 255 && Color.blue(pixel) == 255)
            })
        }
        states.forEachIndexed { index, pixels ->
            states.drop(index + 1).forEach { assertFalse(pixels.contentEquals(it)) }
        }
    }

    @Test
    fun measuredProgressDrawsAnIncreasingArcFromEmptyToFull() {
        val coverage = listOf(0, 1, 3, 5).map { completed ->
            LiveNoticeIcons.progress(completed, 5).pixels().count { Color.alpha(it) == 255 }
        }

        assertEquals(0, coverage.first())
        coverage.zipWithNext().forEach { (before, after) -> assertTrue(after > before) }
    }

    private fun Icon.pixels(): IntArray {
        assertEquals(Icon.TYPE_BITMAP, type)
        val drawable = loadDrawable(RuntimeEnvironment.getApplication()) as BitmapDrawable
        val bitmap = drawable.bitmap
        assertTrue(bitmap.width > 0 && bitmap.height > 0)
        return IntArray(bitmap.width * bitmap.height).also {
            bitmap.getPixels(it, 0, bitmap.width, 0, 0, bitmap.width, bitmap.height)
        }
    }
}
