package org.radiodeck.mobile

import android.os.Bundle
import android.app.Activity
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.viewModels
import androidx.activity.compose.setContent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.viewmodel.compose.viewModel
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

private val mint = Color(0xFF62D9B2)
private val panel = Color(0xFF1C2932)
private val dark = Color(0xFF10181E)
private val quiet = Color(0xFFB2C1C9)
private val amber = Color(0xFFF3CB7C)

class MainActivity : ComponentActivity() {
    private lateinit var discovery: BluetoothDiscovery
    private val model: MobileModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        discovery = BluetoothDiscovery(applicationContext)
        setContent {
            MaterialTheme(colorScheme = darkColorScheme(
                primary = mint, onPrimary = dark, background = dark,
                onBackground = Color(0xFFEDF4F7), surface = panel,
                onSurface = Color(0xFFEDF4F7), onSurfaceVariant = quiet
            )) {
                RadioDeck(discovery, model)
            }
        }
    }

    override fun onStart() {
        super.onStart()
        model.radio.onForeground()
    }
    override fun onStop() {
        if (::discovery.isInitialized && discovery.scanning) discovery.stop("Suche beendet.")
        if (!isChangingConfigurations) model.radio.onBackground()
        super.onStop()
    }
}

private enum class Page(val label: String, val symbol: String) {
    Terminal("Terminal", "›_"), Mailbox("Mailbox", "✉"),
    Devices("Geräte", "⌁"), Settings("Setup", "⚙")
}

@Composable
private fun RadioDeck(discovery: BluetoothDiscovery, model: MobileModel = viewModel()) {
    var page by rememberSaveable { mutableStateOf(Page.Terminal) }
    val window = (LocalContext.current as? Activity)?.window
    val keepScreenOn = model.radio.ready || model.radio.connecting
    DisposableEffect(window, keepScreenOn) {
        if (keepScreenOn) window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        onDispose { if (keepScreenOn) window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) }
    }
    val permissionRequest = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions()
    ) {
        if (discovery.hasPermissions()) discovery.start() else discovery.denied()
    }
    Scaffold(
        containerColor = dark,
        bottomBar = {
            NavigationBar(containerColor = panel) {
                Page.entries.forEach { destination ->
                    NavigationBarItem(
                        selected = page == destination,
                        onClick = {
                            if (destination != Page.Devices && discovery.scanning) discovery.stop("Suche beendet.")
                            page = destination
                        },
                        icon = { Text(destination.symbol, style = MaterialTheme.typography.titleLarge) },
                        label = { Text(destination.label) },
                        colors = NavigationBarItemDefaults.colors(
                            selectedIconColor = mint, selectedTextColor = mint,
                            indicatorColor = dark, unselectedIconColor = quiet,
                            unselectedTextColor = quiet
                        )
                    )
                }
            }
        }
    ) { insets ->
        Column(Modifier.fillMaxSize().padding(insets).padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Spacer(Modifier.height(4.dp))
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("RadioDeck", color = mint, fontWeight = FontWeight.Bold,
                        style = MaterialTheme.typography.headlineMedium)
                    Text(model.callsign + "  ·  Mobile 0.1.0 α8", color = quiet,
                        style = MaterialTheme.typography.labelMedium)
                }
                Surface(color = panel, shape = MaterialTheme.shapes.small) {
                    Text(if (model.radio.ready && model.radio.status != null) "VERO LIVE" else if (model.radio.ready) "STATUS?" else if (model.radio.connecting) "VERBINDE" else "OFFLINE", color = if (model.radio.ready) mint else amber, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.Bold)
                }
            }
            StatusStrip(model)
            Box(Modifier.weight(1f)) {
                when (page) {
                    Page.Terminal -> TerminalPage(model)
                    Page.Mailbox -> MailPage(model)
                    Page.Devices -> DevicesPage(discovery, model) {
                        if (discovery.hasPermissions()) discovery.start()
                        else permissionRequest.launch(discovery.permissions)
                    }
                    Page.Settings -> SettingsPage(model)
                }
            }
        }
    }
}

@Composable
private fun StatusStrip(model: MobileModel) {
    val radio = model.radio
    val status = radio.status
    val lcd = Color(0xFF0B151A)
    val lcdText = Color(0xFFB6F4DC)
    val mutedLcd = Color(0xFF799A92)
    val isVfo = (radio.rxHz != null && radio.rxHz != radio.channelHz) ||
        (status != null && radio.regularChannelCount > 0 && status.channel in radio.regularChannelCount..253)
    val frequency = if (status != null) radio.rxHz ?: radio.channelHz else null
    var showFrequencyEditor by rememberSaveable { mutableStateOf(false) }
    var frequencyText by rememberSaveable { mutableStateOf("") }
    if (showFrequencyEditor) {
        val valid = VeroProtocol.parseSimplexMhz(frequencyText) != null
        AlertDialog(
            onDismissRequest = { showFrequencyEditor = false },
            title = { Text("VFO-Frequenz") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(frequencyText, { frequencyText = it.take(12) },
                        label = { Text("Frequenz in MHz") }, singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        isError = frequencyText.isNotEmpty() && !valid,
                        modifier = Modifier.fillMaxWidth())
                    Text("Simplex FM · RX = TX · 144–146 / 430–440 MHz", color = quiet,
                        style = MaterialTheme.typography.bodySmall)
                    if (frequencyText.isNotEmpty() && !valid) Text("Frequenz außerhalb des unterstützten Bereichs.", color = amber,
                        style = MaterialTheme.typography.bodySmall)
                    if (!radio.canTuneFrequency) Text("Funkgerät muss verbunden sein und darf keinen AX.25-Link haben.", color = amber,
                        style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                Button(enabled = valid && radio.canTuneFrequency, onClick = {
                    if (radio.tuneFrequency(frequencyText)) showFrequencyEditor = false
                }) { Text("Abstimmen") }
            },
            dismissButton = { TextButton(onClick = { showFrequencyEditor = false }) { Text("Abbrechen") } }
        )
    }
    val activity = when {
        status?.tx == true -> "TX"
        status?.rx == true -> "RX"
        status != null -> "STBY"
        radio.connecting -> "LINK"
        else -> "OFF"
    }
    val activityColor = when (activity) {
        "TX" -> Color(0xFFFF766D)
        "RX" -> mint
        else -> mutedLcd
    }
    Card(colors = CardDefaults.cardColors(containerColor = panel)) {
        Column(Modifier.fillMaxWidth().padding(8.dp).background(lcd, RoundedCornerShape(14.dp)).padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(7.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween) {
                Text(radio.radioName ?: "VERO", color = lcdText, fontWeight = FontWeight.Bold,
                    style = MaterialTheme.typography.labelLarge)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Surface(color = activityColor.copy(alpha = 0.16f), shape = RoundedCornerShape(4.dp)) {
                        Text(activity, color = activityColor, modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.labelMedium)
                    }
                    val battery = radio.battery
                    Text(battery?.let { "$it%" } ?: "—%", color = lcdText, style = MaterialTheme.typography.labelMedium)
                    Row(Modifier.width(32.dp).height(11.dp), horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                        repeat(5) { i ->
                            Box(Modifier.weight(1f).fillMaxHeight().background(
                                if (battery != null && battery > i * 20) lcdText else Color(0xFF263B3D), RoundedCornerShape(1.dp)))
                        }
                    }
                }
            }
            Row(Modifier.fillMaxWidth().clickable(enabled = radio.canTuneFrequency) {
                frequencyText = frequency?.let { String.format(Locale.ROOT, "%.6f", it / 1e6) } ?: ""
                showFrequencyEditor = true
            }, horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.Bottom) {
                Text(frequency?.let { String.format(Locale.ROOT, "%.5f", it / 1e6) } ?: "---.-----",
                    fontFamily = FontFamily.Monospace, fontSize = 34.sp, color = lcdText,
                    letterSpacing = (-1).sp, fontWeight = FontWeight.Bold, maxLines = 1)
                Text("MHz", fontSize = 13.sp, color = mutedLcd, modifier = Modifier.padding(bottom = 5.dp))
                Spacer(Modifier.weight(1f))
                if (radio.canTuneFrequency) Text("✎", color = mint, fontSize = 22.sp, modifier = Modifier.padding(bottom = 3.dp))
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text((if (isVfo) "VFO RX" else "KANAL RX") + (status?.let { " · CH ${it.channel}" } ?: ""),
                    color = mutedLcd, style = MaterialTheme.typography.labelSmall)
                Text("S-METER", color = mutedLcd, style = MaterialTheme.typography.labelSmall)
            }
            if (radio.txHz != null && status != null) {
                Text("TX " + String.format(Locale.ROOT, "%.5f MHz", radio.txHz!! / 1e6) +
                    (if (radio.txHz == frequency) " · SIMPLEX" else ""),
                    color = mutedLcd, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.labelSmall)
            }
            if (radio.frequencyMessage.isNotBlank()) Text(radio.frequencyMessage, color = if (radio.frequencyBusy) quiet else mint,
                style = MaterialTheme.typography.labelSmall)
            if (radio.canAcceptCurrentFrequency) TextButton(onClick = radio::acceptCurrentFrequency) {
                Text("Aktuelle Frequenz übernehmen")
            }
            if (!radio.ready && radio.lastFailure.isNotBlank())
                Text(radio.lastFailure, color = amber, style = MaterialTheme.typography.labelSmall)
            SignalMeter(status?.rssi)
        }
    }
}

@Composable
private fun SignalMeter(rssi: Int?) {
    val level = rssi?.coerceIn(0, 15)
    Row(Modifier.fillMaxWidth().height(16.dp), horizontalArrangement = Arrangement.spacedBy(3.dp)) {
        repeat(15) { i ->
            val fill = when {
                level == null || i >= level -> Color(0xFF263B3D)
                i >= 12 -> Color(0xFFFF866A)
                i >= 9 -> amber
                else -> mint
            }
            Box(Modifier.weight(1f).fillMaxHeight().background(fill, RoundedCornerShape(2.dp)))
        }
    }
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        for (tick in listOf("0", "5", "10", "15")) {
            Text(tick, fontFamily = FontFamily.Monospace, color = quiet, style = MaterialTheme.typography.labelSmall)
        }
    }
    Text(level?.let { "RSSI $it / 15" } ?: "RSSI —", color = quiet, style = MaterialTheme.typography.labelSmall)
}

@Composable
private fun TerminalPage(model: MobileModel) {
    var target by rememberSaveable { mutableStateOf("") }
    var message by rememberSaveable { mutableStateOf("") }
    val listState = rememberLazyListState()
    LaunchedEffect(model.terminal.lastOrNull()) {
        if (model.terminal.isNotEmpty()) listState.animateScrollToItem(model.terminal.lastIndex)
    }
    Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(
                value = target, onValueChange = { target = it.take(10) }, label = { Text("Zielrufzeichen") },
                enabled = model.peer == null, singleLine = true, modifier = Modifier.weight(1f)
            )
            if (model.peer == null) Button(
                onClick = { model.connect(target) },
                enabled = model.radio.canStartPeer && model.callsign != "N0CALL" && normalizeCallsign(target) != null
            ) { Text("Verbinden") }
            else OutlinedButton(enabled = !model.radio.sessionConnected || !model.radio.sessionBusy, onClick = model::disconnect) { Text(if (model.radio.sessionConnected) "Trennen" else "Abbrechen") }
        }
        Text(if (!model.radio.ready) "Funkgerät unter Geräte verbinden." else model.radio.sessionState,
            color = quiet, style = MaterialTheme.typography.bodySmall)
        if (model.radio.txProgress.isNotBlank() && model.peer != null)
            Text(model.radio.txProgress, color = amber, style = MaterialTheme.typography.labelSmall)
        if (model.feedback.isNotBlank()) Text(model.feedback, color = quiet, style = MaterialTheme.typography.labelSmall)
        Card(Modifier.weight(1f).fillMaxWidth(), colors = CardDefaults.cardColors(containerColor = Color(0xFF090F14))) {
            if (model.terminal.isEmpty()) Box(Modifier.fillMaxSize().padding(20.dp), contentAlignment = Alignment.Center) {
                Text("Noch keine Nachrichten", color = quiet)
            } else LazyColumn(Modifier.fillMaxSize().padding(12.dp), state = listState,
                verticalArrangement = Arrangement.spacedBy(12.dp)) {
                items(model.terminal) { line ->
                    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        val time = SimpleDateFormat("HH:mm:ss", Locale.getDefault()).format(Date(line.timeMillis))
                        Text("$time  ${line.from}", color = mint,
                            style = MaterialTheme.typography.labelMedium, fontFamily = FontFamily.Monospace)
                        Text(line.body, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(
                value = message, onValueChange = { message = it.take(512) }, label = { Text("Nachricht") },
                enabled = model.radio.sessionConnected && !model.radio.sessionBusy, maxLines = 3, modifier = Modifier.weight(1f)
            )
            Button(enabled = model.radio.sessionConnected && !model.radio.sessionBusy && message.isNotBlank(),
                onClick = { if (model.send(message)) message = "" }) { Text("Senden") }
        }
        Spacer(Modifier.height(6.dp))
    }
}

@Composable
private fun MailPage(model: MobileModel) {
    var to by rememberSaveable { mutableStateOf("") }
    var subject by rememberSaveable { mutableStateOf("") }
    var body by rememberSaveable { mutableStateOf("") }
    var notice by rememberSaveable { mutableStateOf("") }
    var selectedId by rememberSaveable { mutableStateOf<String?>(null) }
    val selected = model.drafts.firstOrNull { it.id == selectedId }
    if (selected != null) AlertDialog(
        onDismissRequest = { selectedId = null },
        title = { Text(selected.subject) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                Text("An: ${selected.to}", color = mint)
                Spacer(Modifier.height(12.dp))
                Text(selected.body)
                Spacer(Modifier.height(12.dp))
                Text("Lokaler Entwurf – nicht übertragen.", color = quiet)
            }
        },
        confirmButton = { TextButton(onClick = { selectedId = null }) { Text("Schließen") } },
        dismissButton = { TextButton(onClick = { model.deleteDraft(selected.id); selectedId = null }) { Text("Löschen") } }
    )
    LazyColumn(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        item { Text("Mailbox", style = MaterialTheme.typography.titleLarge) }
        item { Text("Entwürfe werden nur auf diesem Handy gespeichert. Funk-Mailbox folgt.", color = quiet,
            style = MaterialTheme.typography.bodySmall) }
        item { OutlinedTextField(to, { to = it.take(10) }, Modifier.fillMaxWidth(), label = { Text("An (Rufzeichen)") }, singleLine = true) }
        item { OutlinedTextField(subject, { subject = it.take(80) }, Modifier.fillMaxWidth(), label = { Text("Betreff") }, singleLine = true) }
        item { OutlinedTextField(body, { body = it.take(2048) }, Modifier.fillMaxWidth(), label = { Text("Nachricht") }, minLines = 3, maxLines = 6) }
        item {
            Button(enabled = normalizeCallsign(to) != null && subject.isNotBlank() && body.isNotBlank(),
                modifier = Modifier.fillMaxWidth(), onClick = {
                    if (model.saveDraft(to, subject, body)) {
                        to = ""; subject = ""; body = ""; notice = "Entwurf gespeichert."
                    } else notice = "Entwurfslimit erreicht (100)."
                }) { Text("Entwurf speichern") }
            if (notice.isNotBlank()) Text(notice, color = mint)
        }
        item { HorizontalDivider(); Spacer(Modifier.height(8.dp)); Text("Lokale Entwürfe (${model.drafts.size})", fontWeight = FontWeight.Bold) }
        items(model.drafts, key = { it.id }) { draft ->
            Card(onClick = { selectedId = draft.id }, colors = CardDefaults.cardColors(containerColor = panel)) {
                Column(Modifier.fillMaxWidth().padding(14.dp)) {
                    Text(draft.subject, fontWeight = FontWeight.Medium)
                    Text("An: ${draft.to} · Entwurf", color = quiet, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        item { Spacer(Modifier.height(8.dp)) }
    }
}

@Composable
private fun DevicesPage(discovery: BluetoothDiscovery, model: MobileModel, onScan: () -> Unit) {
    val radio = model.radio
    var selected by rememberSaveable { mutableStateOf<String?>(null) }
    var showOther by rememberSaveable { mutableStateOf(false) }
    val candidates = discovery.devices.filter {
        val n = it.name.uppercase(Locale.ROOT).replace("-", "").replace(" ", "")
        showOther || n.contains("VRN76") || n.contains("VRN7500")
    }.sortedByDescending { it.bonded }
    LazyColumn(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        item { Text("Funkgeräte", style = MaterialTheme.typography.titleLarge) }
        item { Text(radio.state, color = if (radio.ready) mint else quiet) }
        if (radio.ready || radio.connecting) item {
            OutlinedButton(onClick = { radio.disconnect() }, modifier = Modifier.fillMaxWidth()) { Text("Bluetooth trennen") }
        }
        item {
            Button(onClick = { if (discovery.scanning) discovery.stop("Suche beendet.") else onScan() },
                enabled = !radio.connecting && !radio.ready,
                modifier = Modifier.fillMaxWidth()) { Text(if (discovery.scanning) "Suche stoppen" else "Bluetooth-Geräte suchen") }
            Text(discovery.status, color = quiet, style = MaterialTheme.typography.bodySmall)
        }
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Checkbox(checked = showOther, onCheckedChange = { showOther = it })
                Text("Andere Bluetooth-Geräte anzeigen", color = quiet)
            }
        }
        if (candidates.isEmpty()) item { Text("Keine VERO-Funkgeräte gefunden. N76 zuerst koppeln und suchen.", color = quiet) }
        items(candidates, key = { it.address }) { device ->
            Card(colors = CardDefaults.cardColors(containerColor = panel)) {
                Column(Modifier.fillMaxWidth().padding(14.dp)) {
                    Text(device.name, fontWeight = FontWeight.Medium)
                    Text(device.address, color = quiet, fontFamily = FontFamily.Monospace)
                    Text(if (device.bonded) "Gekoppelt" else "BLE erkannt", color = quiet)
                    Button(onClick = { selected = device.address; discovery.stop(); radio.connect(device.address, true) },
                        enabled = device.bonded && discovery.hasPermissions() && !radio.ready && !radio.connecting,
                        modifier = Modifier.fillMaxWidth()) { Text("VERO Classic verbinden") }
                    OutlinedButton(onClick = { selected = device.address; discovery.stop(); radio.connect(device.address, false) },
                        enabled = discovery.hasPermissions() && !radio.ready && !radio.connecting,
                        modifier = Modifier.fillMaxWidth()) { Text("Alternativ: BLE") }
                    if (selected == device.address) Text(radio.state, color = if (radio.ready) mint else amber)
                }
            }
        }
        item { Text("VR-N76 / VR-N7500 · experimenteller Classic-/BLE-Treiber. Vorher andere Funk-Apps trennen.", color = quiet) }
        if (radio.diagnostics.isNotEmpty()) item {
            HorizontalDivider()
            Text("Bluetooth-Protokoll", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(vertical = 8.dp))
            radio.diagnostics.forEach { line -> Text(line, color = quiet, style = MaterialTheme.typography.bodySmall) }
        }
    }
}

@Composable
private fun SettingsPage(model: MobileModel) {
    var call by rememberSaveable(model.callsign) { mutableStateOf(model.callsign) }
    var showLicense by rememberSaveable { mutableStateOf(false) }
    val context = LocalContext.current
    if (showLicense) {
        val license = remember { runCatching { context.assets.open("LICENSE").bufferedReader().use { it.readText() } }
            .getOrDefault("GPLv2: https://github.com/SerpensAlatus/RadioDeck/blob/main/LICENSE") }
        AlertDialog(onDismissRequest = { showLicense = false },
            title = { Text("GNU GPL v2") },
            text = { Text(license, Modifier.heightIn(max = 400.dp).verticalScroll(rememberScrollState()),
                style = MaterialTheme.typography.bodySmall) },
            confirmButton = { TextButton(onClick = { showLicense = false }) { Text("Schließen") } })
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("Stationsprofil", style = MaterialTheme.typography.titleLarge)
        OutlinedTextField(call, { call = it.take(10) }, Modifier.fillMaxWidth(),
            label = { Text("Eigenes Rufzeichen / SSID") }, singleLine = true, enabled = model.peer == null && model.radio.canEditCallsign)
        Button(onClick = { model.saveCallsign(call) }, enabled = model.peer == null && model.radio.canEditCallsign && normalizeCallsign(call) != null) { Text("Speichern") }
        if (model.feedback.isNotBlank()) Text(model.feedback, color = quiet)
        HorizontalDivider()
        Text("Betriebsmodus", fontWeight = FontWeight.Medium)
        Text("Experimenteller VERO-Funkbetrieb. Verbinden und Senden starten Funkverkehr. Bluetooth-Neuverbindungen starten keinen AX.25-Link. Keine automatische Position oder Internetverbindung.", color = quiet)
        HorizontalDivider()
        Text("RadioDeck Mobile 0.1.0-alpha.8", fontWeight = FontWeight.Medium)
        Text("Experimentelle Software ohne Gewährleistung. Quellcode: github.com/SerpensAlatus/RadioDeck", color = quiet)
        OutlinedButton(onClick = { showLicense = true }) { Text("GPLv2-Lizenz") }
    }
}
