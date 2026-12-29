package org.radiodeck.mobile

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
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
import androidx.compose.ui.unit.dp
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

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        discovery = BluetoothDiscovery(applicationContext)
        setContent {
            MaterialTheme(colorScheme = darkColorScheme(
                primary = mint, onPrimary = dark, background = dark,
                onBackground = Color(0xFFEDF4F7), surface = panel,
                onSurface = Color(0xFFEDF4F7), onSurfaceVariant = quiet
            )) {
                RadioDeck(discovery)
            }
        }
    }

    override fun onStop() {
        if (::discovery.isInitialized && discovery.scanning) discovery.stop("Suche beendet.")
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
                    Text(model.callsign + "  ·  Mobile 0.1.0 α", color = quiet,
                        style = MaterialTheme.typography.labelMedium)
                }
                Surface(color = panel, shape = MaterialTheme.shapes.small) {
                    Text("SIMULATION", color = amber, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.Bold)
                }
            }
            StatusStrip(model)
            Box(Modifier.weight(1f)) {
                when (page) {
                    Page.Terminal -> TerminalPage(model)
                    Page.Mailbox -> MailPage(model)
                    Page.Devices -> DevicesPage(discovery) {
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
    Card(colors = CardDefaults.cardColors(containerColor = panel)) {
        Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically) {
            Column {
                Text("STATION", style = MaterialTheme.typography.labelSmall, color = quiet)
                Text(if (model.peer == null) "● Offline" else "● Demo verbunden",
                    color = if (model.peer == null) quiet else mint, fontWeight = FontWeight.Medium)
            }
            Column {
                Text("FUNK", style = MaterialTheme.typography.labelSmall, color = quiet)
                Text("TX gesperrt", color = amber)
            }
            val battery = model.phoneBattery
            if (battery != null) Column {
                Text("HANDY", style = MaterialTheme.typography.labelSmall, color = quiet)
                Text("$battery %", color = mint)
            }
        }
    }
}

@Composable
private fun TerminalPage(model: MobileModel) {
    var target by rememberSaveable { mutableStateOf("TEST") }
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
                enabled = normalizeCallsign(target) != null
            ) { Text("Verbinden") }
            else OutlinedButton(onClick = model::disconnect) { Text("Trennen") }
        }
        Text(if (model.peer == null) "Offline-Demo: Wähle eine Teststation." else "Demo-Link zu " + model.peer,
            color = quiet, style = MaterialTheme.typography.bodySmall)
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
                enabled = model.peer != null, maxLines = 3, modifier = Modifier.weight(1f)
            )
            Button(enabled = model.peer != null && message.isNotBlank(),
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
private fun DevicesPage(discovery: BluetoothDiscovery, onScan: () -> Unit) {
    LazyColumn(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        item { Text("Funkgeräte", style = MaterialTheme.typography.titleLarge) }
        item { Text("Treiber: noch keine Hardware verbunden. Die Suche erkennt gekoppelte Geräte und BLE-Geräte, nicht deren TNC-Funktionen.",
            color = quiet, style = MaterialTheme.typography.bodySmall) }
        item {
            Button(onClick = { if (discovery.scanning) discovery.stop("Suche beendet.") else onScan() },
                modifier = Modifier.fillMaxWidth()) { Text(if (discovery.scanning) "Suche stoppen" else "Bluetooth-Geräte suchen") }
            Text(discovery.status, color = quiet, style = MaterialTheme.typography.bodySmall)
        }
        items(discovery.devices, key = { it.address }) { device ->
            Card(colors = CardDefaults.cardColors(containerColor = panel)) {
                Column(Modifier.fillMaxWidth().padding(14.dp)) {
                    Text(device.name, fontWeight = FontWeight.Medium)
                    Text(device.address, color = quiet, fontFamily = FontFamily.Monospace)
                    Text(if (device.bonded) "Gekoppelt · Kein aktiver TNC" else "BLE erkannt · Kein aktiver TNC",
                        color = amber, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        item {
            HorizontalDivider()
            Text("Geplante Treiber", fontWeight = FontWeight.Bold)
            Text("VR-N76 / VR-N7500 · RT99 · KISS-TNC", color = quiet)
            Text("Protokolle und Funktionen werden vor Freischaltung verifiziert.", style = MaterialTheme.typography.bodySmall, color = quiet)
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
            label = { Text("Eigenes Rufzeichen / SSID") }, singleLine = true, enabled = model.peer == null)
        Button(onClick = { model.saveCallsign(call) }, enabled = model.peer == null && normalizeCallsign(call) != null) { Text("Speichern") }
        if (model.feedback.isNotBlank()) Text(model.feedback, color = quiet)
        HorizontalDivider()
        Text("Betriebsmodus", fontWeight = FontWeight.Medium)
        Text("Offline-Simulation. Keine Funkübertragung, Standortabfrage oder Internetverbindung.", color = quiet)
        HorizontalDivider()
        Text("RadioDeck Mobile 0.1.0-alpha.1", fontWeight = FontWeight.Medium)
        Text("Experimentelle Software ohne Gewährleistung. Quellcode: github.com/SerpensAlatus/RadioDeck", color = quiet)
        OutlinedButton(onClick = { showLicense = true }) { Text("GPLv2-Lizenz") }
    }
}
