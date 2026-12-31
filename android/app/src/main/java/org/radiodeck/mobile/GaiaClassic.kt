package org.radiodeck.mobile

import android.annotation.SuppressLint
import android.bluetooth.BluetoothDevice
import android.bluetooth.BluetoothSocket
import java.io.IOException
import java.util.UUID
import java.util.concurrent.Executors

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
    private val onConnected: () -> Unit,
    private val onData: (ByteArray) -> Unit,
    private val onError: (String) -> Unit
) {
    companion object {
        private val SPP = UUID.fromString("00001101-0000-1000-8000-00805f9b34fb")
    }
    private val lock = Any()
    @Volatile private var closed = false
    @Volatile private var socket: BluetoothSocket? = null
    private val writes = Executors.newSingleThreadExecutor()

    fun start() {
        Thread({
            var last: Exception? = null
            var connected: BluetoothSocket? = null
            // Some VERO firmware exposes a null-authentication SPP service.
            // Only a user-selected, already bonded device is accepted.
            for (secure in listOf(false,true)) {
                if (closed) return@Thread
                var candidate: BluetoothSocket? = null
                try {
                    val opened = if (secure) device.createRfcommSocketToServiceRecord(SPP)
                        else device.createInsecureRfcommSocketToServiceRecord(SPP)
                    candidate = opened
                    synchronized(lock) {
                        if (closed) { opened.close(); return@Thread }
                        socket = opened
                    }
                    opened.connect()
                    connected = opened
                    break
                } catch (e: Exception) {
                    last = e
                    runCatching { candidate?.close() }
                }
            }
            val active = connected
            if (closed) return@Thread
            if (active == null) {
                onError("RFCOMM-Verbindung fehlgeschlagen: ${last?.javaClass?.simpleName ?: "kein SPP"}")
                return@Thread
            }
            try {
                onConnected()
                val decoder = GaiaClassic.Decoder()
                val buffer = ByteArray(2048)
                val input = active.inputStream
                while (!closed) {
                    val count = input.read(buffer)
                    if (count < 0) throw IOException("EOF")
                    if (count > 0) decoder.feed(buffer.copyOf(count)).forEach(onData)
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
    }
}
