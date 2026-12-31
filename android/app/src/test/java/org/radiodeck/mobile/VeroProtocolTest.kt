package org.radiodeck.mobile

import org.junit.Assert.*
import org.junit.Test

class VeroProtocolTest {
    @Test fun commandAndReply() {
        assertArrayEquals(byteArrayOf(0,2,0,4,3), VeroProtocol.command(4,byteArrayOf(3)))
        val m = VeroProtocol.parse(byteArrayOf(0,2,0x80.toByte(),4,0,1,0,2))!!
        assertEquals(4,m.op); assertTrue(m.reply)
        assertEquals(2L,VeroProtocol.number(m.data,2,2))
        assertNull(VeroProtocol.parse(byteArrayOf(0,2,0)))
    }
    @Test fun actualN76ProductId() {
        val reply = VeroProtocol.parse(byteArrayOf(0, 2, 0x80.toByte(), 4, 0, 1, 1, 3))!!
        val id = VeroProtocol.number(reply.data.copyOfRange(1, reply.data.size), 1, 2)?.toInt()
        assertEquals(259, id!!)
        assertEquals("VR-N76", VeroProtocol.radioModel(id))
        assertEquals("VR-N76", VeroProtocol.radioModel(2))
        assertEquals("VR-N7500", VeroProtocol.radioModel(1))
        assertNull(VeroProtocol.radioModel(260))
        assertNull(VeroProtocol.radioModel(null))
    }
    @Test fun directFrequencyCommandUsesSameRxTxAndNoSatelliteFlags() {
        val hz = 144950000L
        val command = VeroProtocol.directSimplex(hz)!!
        assertEquals(16, command.size)
        assertEquals(hz, VeroProtocol.number(command,0,4)!!)
        assertEquals(hz, VeroProtocol.number(command,4,4)!!)
        assertTrue((8..13).all { VeroProtocol.u(command[it]) == 0 })
        assertEquals(25000L, VeroProtocol.number(command,14,2)!!)
        val normalMode = command.copyOfRange(0,14)
        normalMode[13] = 0x40
        val mode = VeroProtocol.frequencyMode(normalMode)!!
        assertTrue(mode.active)
        assertEquals(hz, mode.rx!!)
        assertEquals(hz, mode.tx!!)
        assertNull(VeroProtocol.directSimplex(156800000L))
    }
    @Test fun simplexFrequencyParsingAndPreservingHiddenVfo() {
        assertEquals(144950000L, VeroProtocol.parseSimplexMhz("144,950")!!)
        assertEquals(433500000L, VeroProtocol.parseSimplexMhz("433.500")!!)
        assertNull(VeroProtocol.parseSimplexMhz("156.8"))
        val original = ByteArray(25) { 0 }
        original[0] = 252.toByte()
        original[13] = 0x52 // keep bandwidth and power flags
        original[15] = 65
        val updated = VeroProtocol.simplexVfoRecord(original, 252, 32, 144950000L)!!
        assertTrue(VeroProtocol.readbackMatches(updated, 252, 144950000L))
        assertEquals(0x52, VeroProtocol.u(updated[13]))
        assertEquals(65, VeroProtocol.u(updated[15]))
        assertNull(VeroProtocol.simplexVfoRecord(original, 2, 32, 144950000L))
        assertFalse(VeroProtocol.readbackMatches(updated, 252, 145000000L))
    }
    @Test fun selectingHiddenVfoPreservesOtherSettings() {
        val raw = ByteArray(20) { 0 }
        raw[0] = 0x25; raw[1] = 0x27; raw[9] = 0x03
        raw[10] = 0x57
        val select = VeroProtocol.selectVfoA(raw, 252, 32)!!
        val decoded = VeroProtocol.tuningSettings(select)!!
        assertEquals(252, decoded.channelA)
        assertEquals(53, decoded.channelB)
        assertEquals(0x17, VeroProtocol.u(select[1]))
        assertEquals(0x57, VeroProtocol.u(select[10]))
        assertNull(VeroProtocol.selectVfoA(raw, 2, 32))
    }
    @Test fun keypadVfoChannelIsExplicitOnTx() {
        val status = VeroProtocol.status(byteArrayOf(0, 0xc0.toByte(), 0, 0x3c))!!
        assertEquals(252, status.channel)
        val frame = Ax25.encode("DG2GSV", "DG3GMS", 0x3f, true)
        val fragments = VeroProtocol.fragments(frame, 200, VeroProtocol.transmitChannel(status, null))
        assertEquals(1, fragments.size)
        assertEquals(0xc0, VeroProtocol.u(fragments.single()[0]))
        assertEquals(252, VeroProtocol.u(fragments.single().last()))
        assertArrayEquals(frame, VeroProtocol.Fragments().accept(fragments.single()))
    }
    @Test fun dualWatchDoesNotSendOnUnexpectedChannel() {
        val status = VeroProtocol.status(byteArrayOf(8, 0xc0.toByte(), 0, 0x3c))!!
        assertNull(VeroProtocol.transmitChannel(status, null))
        assertNull(VeroProtocol.transmitChannel(status, VeroProtocol.TuningSettings(252, 5)))
        assertEquals(252, VeroProtocol.transmitChannel(status, VeroProtocol.TuningSettings(5, 252))!!)
    }
    @Test fun fragmentReassembly() {
        val frame = ByteArray(150) { it.toByte() }
        val chunks = VeroProtocol.fragments(frame, 15)
        val rx = VeroProtocol.Fragments()
        assertNull(rx.accept(chunks[2]))
        chunks.dropLast(1).forEach { assertNull(rx.accept(it)) }
        assertArrayEquals(frame,rx.accept(chunks.last()))
    }
    @Test fun actualStatusFields() {
        val s = VeroProtocol.status(byteArrayOf(0x10,0x30,0x90.toByte(),4))!!
        assertTrue(s.rx); assertFalse(s.tx)
        assertEquals(9,s.rssi); assertEquals(19,s.channel)
    }
    @Test fun ax25PeerRoundTrip() {
        val tx = Ax25.encode("DG2GSV-4","DG3GMS",0x3f,true)
        val decoded = Ax25.decode(tx)!!
        assertEquals("DG2GSV-4",decoded.to)
        assertEquals("DG3GMS",decoded.from)
        assertTrue(decoded.command); assertEquals(0x3f, decoded.control)
        assertNull(Ax25.decode(ByteArray(14)))
    }
    @Test fun idleAndResetDoNotTransmitWithoutNewUserConnect() {
        var now = 0L
        val frames = mutableListOf<ByteArray>()
        val session = Ax25Session({"DG2GSV"}, { frames.add(it); true }, {}, { _, _ -> }, {}, { now })
        val unsolicited = Ax25.decode(Ax25.encode("DG2GSV", "DG3GMS", 0x3f, true))!!
        session.receive(unsolicited)
        session.tick()
        assertTrue(frames.isEmpty())
        assertTrue(session.open("DG3GMS"))
        assertTrue(session.hasTraffic)
        session.tick()
        assertEquals(1, frames.size)
        session.reset("Bluetooth verloren")
        now = 30000
        session.receive(unsolicited)
        session.tick()
        assertFalse(session.hasTraffic)
        assertEquals(1, frames.size)
    }
    @Test fun connectRequiresPeerUaAndSendRequiresPeerRr() {
        var now = 0L
        val frames = mutableListOf<ByteArray>()
        val delivered = mutableListOf<String>()
        val incoming = mutableListOf<String>()
        val session = Ax25Session({"DG2GSV"}, { frames.add(it); true }, {},
            { _, message -> incoming.add(message) }, { delivered.add(it) }, { now })
        assertTrue(session.open("DG3GMS"))
        session.tick()
        assertEquals(0x3f,Ax25.decode(frames.last())!!.control)
        assertFalse(session.connected)
        session.receive(Ax25.decode(Ax25.encode("DG2GSV","DG3GMS",0x73,false))!!)
        assertTrue(session.connected)
        assertTrue(session.send("hello"))
        session.tick()
        assertTrue(delivered.isEmpty())
        session.receive(Ax25.decode(Ax25.encode("DG2GSV","DG3GMS",0x31,false))!!)
        assertEquals(listOf("hello"),delivered)
        session.receive(Ax25.decode(Ax25.encode("DG2GSV","DG3GMS",0x30,true,"reply".toByteArray()))!!)
        assertEquals(listOf("reply"),incoming)
        session.tick()
        assertEquals(0x31,Ax25.decode(frames.last())!!.control)
    }
}
