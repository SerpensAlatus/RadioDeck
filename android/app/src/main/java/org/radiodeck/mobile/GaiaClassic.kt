package org.radiodeck.mobile

import android.annotation.SuppressLint
import android.bluetooth.BluetoothDevice
import android.bluetooth.BluetoothSocket
import java.io.IOException
import java.util.UUID
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.ConcurrentHashMap

/** GAIA is a stream on RFCOMM, not the raw messages carried by BLE. */
internal object GaiaClassic {
    fun encode(command: ByteArray): ByteArray {
        require(command.size in 4..259)
        return byteArrayOf(0xff.toByte(),1,0,(command.size-4).toByte()) + command
    }
    class Decoder {
        private var pending = byteArrayOf()
        fun feed(bytes: ByteArray): List<ByteArray> {
            val result = mutableListOf<ByteArray>()
            pending += bytes
            var pos = 0
            while (pos + 1 < pending.size) {
                if (VeroProtocol.u(pending[pos]) != 255 || VeroProtocol.u(pending[pos+1]) != 1) {
                    pos++; continue
                }
                if (pending.size-pos < 8) break
                val flags = VeroProtocol.u(pending[pos+2])
                val len = VeroProtocol.u(pending[pos+3]) + 8 + (flags and 1)
                if (pending.size-pos < len) break
                // The normal VERO transport uses no checksum. Do not silently
                // accept unsupported frame flags as valid data.
                if (flags == 0) result.add(pending.copyOfRange(pos+4,pos+len))
                pos += len
            }
            pending = pending.copyOfRange(pos,pending.size)
            return result
        }
    }
}

/** RFCOMM SPP resolved by the public Android SDP API. Socket I/O is off the UI thread;
 * cancelling closes any pending or connected socket, which also interrupts read/connect. */
@SuppressLint("MissingPermission")
internal class ClassicVeroLink(
    private val device: BluetoothDevice,
    private val onConnected: (ByteArray) -> Unit,
    private val onProgress: (String) -> Unit,
    private val onData: (ByteArray) -> Unit,
    private val onError: (String) -> Unit
) {
    companion object {
        private val SPP = UUID.fromString("00001101-0000-1000-8000-00805f9b34fb")
        private val knownChannel = ConcurrentHashMap<String, Int>()
    }
    private val lock = Any()
    @Volatile private var closed = false
    @Volatile private var socket: BluetoothSocket? = null
    private val writes = Executors.newSingleThreadExecutor()

    private val timers = Executors.newSingleThreadScheduledExecutor()

    // A socket alone does not establish a VERO control connection. Some radios
    // advertise a stale RFCOMM channel in SDP. Confirm each candidate with a
    // read-only GET_DEV_INFO before using it. Source for transport behavior:
    // HTCommander BluetoothClassicPlugin.kt (public source, independent implementation).
    private data class Candidate(val label: String, val channel: Int? = null,
        val open: () -> BluetoothSocket)

    fun start() {
        Thread({
            var last = "Kein VERO-Steuerkanal"
            var active: BluetoothSocket? = null
            var decoder: GaiaClassic.Decoder? = null
            var info: ByteArray? = null
            val fixed = runCatching {
                device.javaClass.getMethod("createInsecureRfcommSocket", Integer.TYPE)
            }.getOrNull()
            val candidates = mutableListOf<Candidate>()
            val cached = knownChannel[device.address]
            fun addFixed(ch: Int) {
                if (fixed != null) candidates.add(Candidate("RFCOMM CH $ch", ch) {
                    fixed.invoke(device, ch) as BluetoothSocket
                })
            }
            if (cached != null) addFixed(cached)
            candidates.add(Candidate("SPP ohne Authentifizierung") {
                device.createInsecureRfcommSocketToServiceRecord(SPP)
            })
            candidates.add(Candidate("SPP mit Authentifizierung") {
                device.createRfcommSocketToServiceRecord(SPP)
            })
            // Channels 1 and 4 are known to be used by the VERO family; try those first.
            for (ch in (listOf(1,4) + (2..12)).distinct()) if (ch != cached) addFixed(ch)
            if (fixed == null) onProgress("Android: direkte RFCOMM-Kanäle nicht verfügbar")
            for ((index, c) in candidates.withIndex()) {
                if (closed) return@Thread
                onProgress("Versuch ${index+1}/${candidates.size}: ${c.label}")
                var opened: BluetoothSocket? = null
                val finished = AtomicBoolean(false)
                var timer: java.util.concurrent.ScheduledFuture<*>? = null
                try {
                    val candidate = c.open()
                    opened = candidate
                    synchronized(lock) {
                        if (closed) { candidate.close(); return@Thread }
                        socket = candidate
                        timer = timers.schedule({
                            if (finished.compareAndSet(false, true)) runCatching { candidate.close() }
                        }, 8, TimeUnit.SECONDS)
                    }
                    candidate.connect()
                    onProgress("${c.label}: prüfe VERO-Antwort")
                    candidate.outputStream.write(GaiaClassic.encode(VeroProtocol.command(VeroProtocol.INFO, byteArrayOf(3))))
                    candidate.outputStream.flush()
                    val d = GaiaClassic.Decoder()
                    val buffer = ByteArray(2048)
                    while (!closed && !finished.get()) {
                        val count = candidate.inputStream.read(buffer)
                        if (count < 0) throw IOException("EOF vor VERO-Geräteantwort")
                        val reply = d.feed(buffer.copyOf(count)).firstOrNull {
                            val m = VeroProtocol.parse(it)
                            m != null && m.reply && m.op == VeroProtocol.INFO && m.data.size >= 4
                                && VeroProtocol.u(m.data[0]) == 0 &&
                                VeroProtocol.radioModel(VeroProtocol.number(m.data, 2, 2)?.toInt()) != null
                        }
                        if (reply != null) {
                            if (!finished.compareAndSet(false, true)) throw IOException("Zeitlimit")
                            info = reply; active = candidate; decoder = d
                            c.channel?.let { knownChannel[device.address] = it }
                            onProgress("${c.label}: VERO bestätigt")
                            break
                        }
                    }
                    if (active != null) break
                    throw IOException("Keine VERO-Geräteantwort")
                } catch (e: Exception) {
                    val cause = e.cause ?: e
                    last = "${c.label}: ${cause.javaClass.simpleName} · ${cause.message ?: "keine Details"}".take(210)
                    if (!closed) onProgress(last)
                    runCatching { opened?.close() }
                    synchronized(lock) { if (socket === opened) socket = null }
                } finally {
                    finished.set(true)
                    timer?.cancel(false)
                }
                if (!closed) Thread.sleep(300)
            }
            val connected = active
            val verified = info
            val d = decoder
            if (closed) return@Thread
            if (connected == null || verified == null || d == null) {
                onError("RFCOMM fehlgeschlagen: $last")
                return@Thread
            }
            try {
                onConnected(verified)
                val buffer = ByteArray(2048)
                val input = connected.inputStream
                while (!closed) {
                    val count = input.read(buffer)
                    if (count < 0) throw IOException("EOF")
                    if (count > 0) d.feed(buffer.copyOf(count)).forEach(onData)
                }
            } catch (e: Exception) {
                if (!closed) onError("RFCOMM getrennt: ${e.javaClass.simpleName}" + (e.message?.take(100)?.let { " · $it" } ?: ""))
            }
        }, "radiodeck-rfcomm").apply { isDaemon = true; start() }
    }

    fun write(data: ByteArray, complete: (Boolean) -> Unit): Boolean {
        if (closed || socket?.isConnected != true) return false
        return runCatching {
            writes.execute {
                val ok = runCatching {
                    val active = socket ?: throw IOException("No socket")
                    active.outputStream.write(GaiaClassic.encode(data))
                    active.outputStream.flush()
                }.isSuccess
                if (!closed) complete(ok)
            }
        }.isSuccess
    }

    fun close() {
        synchronized(lock) {
            closed = true
            runCatching { socket?.close() }
            socket = null
        }
        writes.shutdownNow()
        timers.shutdownNow()
    }
}
