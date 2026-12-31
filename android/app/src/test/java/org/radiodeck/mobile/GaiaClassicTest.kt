package org.radiodeck.mobile

import org.junit.Assert.*
import org.junit.Test

class GaiaClassicTest {
    @Test fun gaiaFrameCarriesPayloadLengthNotCommandLength() {
        val cmd = VeroProtocol.command(4,byteArrayOf(3))
        assertArrayEquals(byteArrayOf(0xff.toByte(),1,0,1,0,2,0,4,3),GaiaClassic.encode(cmd))
    }
    @Test fun partialAndMultipleFramesAreReassembled() {
        val first = VeroProtocol.command(4,byteArrayOf(3))
        val second = VeroProtocol.command(20)
        val a = GaiaClassic.encode(first)
        val b = GaiaClassic.encode(second)
        val parser = GaiaClassic.Decoder()
        assertTrue(parser.feed(byteArrayOf(5,6)+a.copyOfRange(0,3)).isEmpty())
        val result = parser.feed(a.copyOfRange(3,a.size)+b)
        assertEquals(2,result.size)
        assertArrayEquals(first,result[0])
        assertArrayEquals(second,result[1])
    }
}
