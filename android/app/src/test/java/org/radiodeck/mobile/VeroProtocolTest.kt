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
