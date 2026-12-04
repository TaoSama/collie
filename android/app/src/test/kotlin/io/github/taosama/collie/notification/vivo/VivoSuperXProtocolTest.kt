package io.github.taosama.collie.notification.vivo

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class VivoSuperXProtocolTest {

    @Test
    fun originOsGenerationComesFromTheNumericVivoOsVersionProperty() {
        assertEquals(16, VivoSuperX.originOsMajorVersion(mapOf("ro.vivo.os.version" to "16")))
        assertEquals(16, VivoSuperX.originOsMajorVersion(mapOf("ro.vivo.os.version" to "16.1.0")))
        // The marketing OriginOS version is a different numbering and must not drive the gate.
        assertNull(
            VivoSuperX.originOsMajorVersion(
                mapOf(
                    "ro.build.version.originos" to "6",
                    "ro.vivo.os.build.display.id" to "OriginOS 6.0.1",
                ),
            ),
        )
        assertNull(VivoSuperX.originOsMajorVersion(emptyMap()))
        assertNull(VivoSuperX.originOsMajorVersion(mapOf("ro.vivo.os.version" to "unknown")))
    }

    @Test
    fun superXRequiresConfiguredAllowListAndOriginOs6() {
        val originOs6 = mapOf("ro.vivo.os.version" to "16")
        val originOs5 = mapOf("ro.vivo.os.version" to "15")
        // Synthetic ids only: the real vendor allow-list is machine-local build configuration.
        val allowed = listOf("com.example.vivo.superx.acceptance")

        assertTrue(VivoSuperX.supportsSuperX(originOs6, "com.example.vivo.superx.acceptance", allowed))
        assertFalse(VivoSuperX.supportsSuperX(originOs6, "io.github.taosama.collie", allowed))
        assertFalse(VivoSuperX.supportsSuperX(originOs5, "com.example.vivo.superx.acceptance", allowed))
        assertFalse(VivoSuperX.supportsSuperX(emptyMap(), "com.example.vivo.superx.acceptance", allowed))
    }

    @Test
    fun parseAllowedPackagesSplitsSeparatorsTrimsAndDeduplicates() {
        assertEquals(
            listOf("com.example.one", "com.example.two", "com.example.three"),
            VivoSuperX.parseAllowedPackages(
                " com.example.one,com.example.two\ncom.example.one;com.example.three ",
            ),
        )
        assertEquals(emptyList<String>(), VivoSuperX.parseAllowedPackages("  , ; \n"))
        assertEquals(emptyList<String>(), VivoSuperX.parseAllowedPackages(null))
    }

    @Test
    fun cardSpecMapsCopyAndClampsButtonsToThree() {
        val spec = buildSuperXCardSpec(
            title = "批准接入？",
            body = "Collie Hub 请求岛通道",
            brand = "Collie",
            status = "1待确认",
            hint = "待你查看",
            buttons = listOf("同意", "稍后", "拒绝", "第四个"),
        )

        assertEquals(listOf("同意", "稍后", "拒绝"), spec.buttons)
        assertEquals("批准接入？", spec.title)
        assertEquals("Collie Hub 请求岛通道", spec.content)
        assertEquals("Collie", spec.left)
        assertEquals("1待确认", spec.right)
        assertEquals("批准接入？", spec.highlight)
        assertEquals("Collie Hub 请求岛通道", spec.normal)
        assertEquals("1待确认", spec.sub)
        assertEquals("待你查看", spec.assist)
    }

    @Test
    fun cardSpecFiltersBlankButtonsAndFallsBackToBrandText() {
        val spec = buildSuperXCardSpec(
            title = "  ",
            body = "",
            brand = "Collie",
            status = "",
            hint = "",
            buttons = listOf("  ", "已看", ""),
        )

        assertEquals(listOf("已看"), spec.buttons)
        assertEquals("Collie", spec.title)
        assertEquals("Collie", spec.content)
        assertEquals("Collie", spec.right)
        assertEquals("Collie", spec.assist)
    }

    @Test
    fun whitelistAndSceneConstantsMatchTheVerifiedProtocol() {
        assertEquals(3, VivoSuperX.MAX_BUTTONS)
        assertEquals(8, VivoSuperX.TEMPLATE_BUTTONS)
        assertEquals(9, VivoSuperX.TEMPLATE_FOCUS)
        assertEquals("VIVO_SUPERX_TAG", VivoSuperX.TAG)
        assertEquals(15, VivoSuperX.SCENES.size)
        assertTrue(VivoSuperX.SCENES.contains("NAVIGATION"))
        assertTrue(VivoSuperX.SCENES.contains("CRITICAL"))
        assertEquals(3, VivoSuperX.BUTTON_COLORS.size)
    }
}
