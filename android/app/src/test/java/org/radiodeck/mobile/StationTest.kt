package org.radiodeck.mobile

import org.junit.Assert.*
import org.junit.Test

class StationTest {
    @Test fun callsignNormalization() {
        assertEquals("TEST-15", normalizeCallsign(" test-15 "))
        assertEquals("N0CALL", normalizeCallsign("N0CALL-0"))
        assertNull(normalizeCallsign("TEST-16"))
        assertNull(normalizeCallsign("TEST X"))
        assertNull(normalizeCallsign(""))
    }

    @Test fun demoDoesNotSendWhenDisconnected() {
        val station = DemoTransport({ "N0CALL" }, { 42L })
        assertTrue(station.send("Hello").isEmpty())
        assertFalse(station.connect("invalid call"))
        assertNull(station.connectedPeer)
        assertTrue(station.connect("TEST"))
        val lines = station.send("Hello")
        assertEquals(listOf("N0CALL", "TEST"), lines.map { it.from })
        assertEquals("Demo-Echo: Hello", lines.last().body)
        assertEquals(42L, lines.first().timeMillis)
        assertTrue(station.send(" ").isEmpty())
        assertFalse(station.capabilities.radioBattery)
        assertFalse(station.capabilities.remoteMailbox)
        station.disconnect()
        assertTrue(station.send("Hello").isEmpty())
    }
}
