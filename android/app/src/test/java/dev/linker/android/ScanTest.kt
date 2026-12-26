package dev.linker.android

import org.junit.Assert.assertEquals
import org.junit.Test

class ScanTest {
    @Test
    fun subscriptionAddress() {
        assertEquals(Scanned.Subscription("https://example.com/sub?token=x"), classifyScan(" https://example.com/sub?token=x\n"))
        assertEquals(Scanned.Subscription("http://10.0.2.2:18080/sub"), classifyScan("http://10.0.2.2:18080/sub"))
    }

    @Test
    fun clashInstallLink() {
        assertEquals(
            Scanned.Subscription("https://example.com/s?a=1&b=2"),
            classifyScan("clash://install-config?url=https%3A%2F%2Fexample.com%2Fs%3Fa%3D1%26b%3D2&name=x"),
        )
        assertEquals(Scanned.Unknown, classifyScan("clash://install-config?name=x"))
    }

    @Test
    fun shareLinks() {
        val one = "vless://uuid@example.com:443?security=reality#Tokyo"
        assertEquals(Scanned.Lines(one), classifyScan(one))
        val two = "ss://YWVzLTEyOC1nY206cGFzcw@1.2.3.4:8388#A\nhysteria2://pw@h.example:443#B"
        assertEquals(Scanned.Lines(two), classifyScan(two))
    }

    @Test
    fun singBoxConfig() {
        val config = """{"outbounds":[{"type":"trojan","tag":"T","server":"t.example.com","server_port":443,"password":"p"}]}"""
        assertEquals(Scanned.Lines(config), classifyScan(config))
        val list = """[{"type":"vless","server":"v.example.com","server_port":443,"uuid":"u"}]"""
        assertEquals(Scanned.Lines(list), classifyScan(list))
        assertEquals(Scanned.Unknown, classifyScan("""{"hello":"world"}"""))
    }

    @Test
    fun somethingElse() {
        assertEquals(Scanned.Unknown, classifyScan(""))
        assertEquals(Scanned.Unknown, classifyScan("WIFI:S:home;T:WPA;P:secret;;"))
        assertEquals(Scanned.Unknown, classifyScan("hello world"))
        // A web address next to a share link is not one subscription.
        assertEquals(Scanned.Unknown, classifyScan("https://a.example\nvless://u@b:1"))
    }
}
