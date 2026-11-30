import QtQuick 2.9
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.3
import QtQuick.Window 2.2

import MultiScreen 1.0
import "ConsoleStyle.js" as Style

// Control panel for streaming one Vibepollo host across several screens.
// Every row is one stream with its own client identity; the user starts,
// stops, mutes and configures each by hand. The streams run as separate
// Moonlight windows and end when this window closes.
FocusScope {
    id: page
    objectName: qsTr("Multi-screen")

    property string hostUuid
    property string hostName
    property string hostAddress
    // The host's app names as Moonlight last fetched them (see PcView).
    property var hostApps: []

    // One map per stream, see MultiScreenController::loadSlots().
    property var slots: []
    property string errorText

    readonly property var screens: MultiScreen.screens
    readonly property var slotStates: MultiScreen.slotStates
    readonly property var running: MultiScreen.runningSlots
    readonly property bool checking: slotStates.indexOf("checking") >= 0
    readonly property int pairedCount: {
        var count = 0
        for (var i = 0; i < slots.length; i++) {
            if (slotStates[i] === "paired") count++
        }
        return count
    }
    readonly property int runningCount: {
        var count = 0
        for (var i = 0; i < running.length; i++) {
            if (running[i]) count++
        }
        return count
    }

    readonly property var resolutionChoices: ["native", "settings", "1280x720", "1920x1080", "2560x1440", "3440x1440", "3840x2160"]
    readonly property var fpsChoices: ["native", "settings", "30", "60", "90", "120", "144", "165", "240"]
    readonly property var displayModeChoices: ["borderless", "fullscreen", "windowed", "settings"]
    readonly property var onOff: ["settings", "on", "off"]
    // Further per-stream settings, passed to the stream on start. Every
    // other Moonlight setting is under "All settings…" for that stream.
    readonly property var advancedOptions: [
        { "key": "codec", "label": qsTr("Video codec"), "values": ["settings", "auto", "H.264", "HEVC", "AV1", "PyroWave"] },
        { "key": "decoder", "label": qsTr("Video decoder"), "values": ["settings", "auto", "hardware", "software"] },
        { "key": "hdr", "label": qsTr("HDR"), "values": onOff },
        { "key": "yuv444", "label": qsTr("YUV 4:4:4"), "values": onOff },
        { "key": "vsync", "label": qsTr("V-Sync"), "values": onOff },
        { "key": "framePacing", "label": qsTr("Frame pacing"), "values": onOff },
        { "key": "vrr", "label": qsTr("VRR"), "values": onOff },
        { "key": "audioConfig", "label": qsTr("Audio channels"), "values": ["settings", "stereo", "5.1-surround", "7.1-surround"] },
        { "key": "captureKeys", "label": qsTr("System key combos"), "values": ["settings", "never", "fullscreen", "always"] },
        { "key": "multiController", "label": qsTr("Multiple controllers"), "values": onOff },
        { "key": "performanceOverlay", "label": qsTr("Performance overlay"), "values": onOff }
    ]

    function valueLabel(value) {
        switch (value) {
        case "settings": return qsTr("From this stream's settings")
        case "on": return qsTr("On")
        case "off": return qsTr("Off")
        case "auto": return qsTr("Automatic")
        case "hardware": return qsTr("Hardware")
        case "software": return qsTr("Software")
        case "stereo": return qsTr("Stereo")
        case "5.1-surround": return qsTr("5.1 surround")
        case "7.1-surround": return qsTr("7.1 surround")
        case "never": return qsTr("Never")
        case "fullscreen": return qsTr("Only in fullscreen")
        case "always": return qsTr("Always")
        default: return value
        }
    }

    Component.onCompleted: {
        slots = MultiScreen.loadSlots(hostUuid)
        refresh()
    }

    function refresh() { MultiScreen.checkSlots(hostAddress, slots.length) }
    function save() { MultiScreen.saveSlots(hostUuid, slots) }
    function isRunning(slot) { return running[slot] === true }

    function setSlotValue(slot, key, value) {
        var copy = slots.slice()
        var config = Object.assign({}, copy[slot])
        config[key] = value
        copy[slot] = config
        slots = copy
        save()
    }

    function addSlot() {
        var config = MultiScreen.defaultSlot(slots.length)
        // Suggest the first screen no stream uses yet.
        for (var i = 0; i < screens.length; i++) {
            var used = false
            for (var j = 0; j < slots.length; j++) {
                if (slots[j].screen === screens[i].index) used = true
            }
            if (!used) { config.screen = screens[i].index; break }
        }
        if (config.screen < 0 && screens.length > 0) config.screen = screens[0].index
        slots = slots.concat([config])
        save()
        refresh()
    }

    function removeLastSlot() {
        if (slots.length <= 1 || isRunning(slots.length - 1)) return
        slots = slots.slice(0, slots.length - 1)
        save()
        refresh()
    }

    // Apps to offer for a stream: Desktop and Remote Monitor first, then the
    // host's apps without Vibepollo's control tiles, then the current value.
    function appChoices(current) {
        var hidden = ["resume", "terminate", "disconnect monitor", "disconnect input"]
        var list = ["Desktop", "Remote Monitor"]
        var add = function(name) {
            if (!name) return
            for (var i = 0; i < list.length; i++) {
                if (list[i].toLowerCase() === name.toLowerCase()) return
            }
            list.push(name)
        }
        for (var i = 0; i < hostApps.length; i++) {
            if (hidden.indexOf(hostApps[i].toLowerCase()) < 0) add(hostApps[i])
        }
        add(current)
        return list
    }

    function screenAt(index) {
        for (var i = 0; i < screens.length; i++) {
            if (screens[i].index === index) return screens[i]
        }
        return null
    }

    function screenLabel(screen) {
        if (!screen) return qsTr("Disconnected screen")
        var label = screen.model && screen.model.length ? screen.model : screen.name
        return qsTr("Screen %1: %2 (%3×%4, %5 Hz)").arg(screen.index).arg(label)
                   .arg(screen.pixelWidth).arg(screen.pixelHeight).arg(screen.refreshRate)
    }

    function resolutionLabel(value, screen) {
        if (value === "native") return screen ? qsTr("Like the screen (%1×%2)").arg(screen.pixelWidth).arg(screen.pixelHeight) : qsTr("Like the screen")
        if (value === "settings") return qsTr("From this stream's settings")
        return value.replace("x", "×")
    }

    function fpsLabel(value, screen) {
        if (value === "native") return screen ? qsTr("Like the screen (%1 Hz)").arg(screen.refreshRate) : qsTr("Like the screen")
        if (value === "settings") return qsTr("From this stream's settings")
        return qsTr("%1 FPS").arg(value)
    }

    function displayModeLabel(value) {
        switch (value) {
        case "borderless": return qsTr("Borderless window")
        case "fullscreen": return qsTr("Fullscreen")
        case "windowed": return qsTr("Window")
        default: return qsTr("From this stream's settings")
        }
    }

    function stateText(slot) {
        if (isRunning(slot)) return qsTr("Streaming")
        switch (slotStates[slot]) {
        case "checking": return qsTr("Checking…")
        case "pairing": return qsTr("Pairing…")
        case "paired": return qsTr("Ready")
        case "unpaired": return qsTr("Not paired")
        case "offline": return qsTr("Host not reachable")
        case "error": return qsTr("Check failed")
        default: return ""
        }
    }

    function stateColor(slot) {
        if (isRunning(slot)) return Style.ok
        var state = slotStates[slot]
        return state === "paired" ? Style.ok : state === "checking" || state === "pairing" ? Style.muted
             : state === "offline" || state === "error" ? Style.error : Style.warning
    }

    Connections {
        target: MultiScreen
        function onPairingFinished(slot) { page.refresh() }
        function onStreamFailed(slot, message) { page.errorText = qsTr("Stream %1: %2").arg(slot + 1).arg(message) }
    }

    ConsoleBackdrop { anchors.fill: parent; z: -1 }

    Flickable {
        id: flick
        anchors.fill: parent
        anchors.topMargin: Style.px(72, page.Window.window)
        contentHeight: column.implicitHeight + Style.px(48, page.Window.window)
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: ScrollBar { }

        ColumnLayout {
            id: column
            x: Style.px(48, page.Window.window)
            width: flick.width - 2 * x
            spacing: Style.px(16, page.Window.window)

            // Title and panel-wide actions.
            RowLayout {
                Layout.fillWidth: true
                spacing: Style.px(12, page.Window.window)
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: Style.px(4, page.Window.window)
                    ConsoleText { role: "title"; text: qsTr("Multi-screen: %1").arg(page.hostName) }
                    ConsoleText {
                        role: "secondary"
                        text: qsTr("%1 of %2 streams ready · %3 running").arg(page.pairedCount).arg(page.slots.length).arg(page.runningCount)
                    }
                }
                ConsoleButton {
                    text: qsTr("Check again")
                    enabled: !page.checking && MultiScreen.pairingSlot < 0
                    onClicked: page.refresh()
                }
                ConsoleButton {
                    text: qsTr("Stop all")
                    enabled: page.runningCount > 0
                    onClicked: MultiScreen.stopAll()
                }
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "secondary"
                wrapMode: Text.Wrap
                text: qsTr("Start the streams one after another: start stream 1, wait until it shows the picture, then start the next one. Each stream opens its own window on the chosen screen and ends when you close it or this window.")
            }

            // The client's screens to scale, with the streams placed on them.
            Item {
                id: layoutArea
                Layout.fillWidth: true
                Layout.preferredHeight: Style.px(170, page.Window.window)

                readonly property var bounds: {
                    var minX = 0, minY = 0, maxX = 1, maxY = 1
                    for (var i = 0; i < page.screens.length; i++) {
                        var s = page.screens[i]
                        if (i === 0 || s.x < minX) minX = s.x
                        if (i === 0 || s.y < minY) minY = s.y
                        if (i === 0 || s.x + s.width > maxX) maxX = s.x + s.width
                        if (i === 0 || s.y + s.height > maxY) maxY = s.y + s.height
                    }
                    return { "x": minX, "y": minY, "w": Math.max(1, maxX - minX), "h": Math.max(1, maxY - minY) }
                }
                readonly property real factor: Math.min(width / bounds.w, height / bounds.h)
                readonly property real offsetX: (width - bounds.w * factor) / 2
                readonly property real offsetY: (height - bounds.h * factor) / 2

                Repeater {
                    model: page.screens
                    delegate: Rectangle {
                        id: screenRect
                        readonly property var streamsHere: {
                            var list = []
                            for (var i = 0; i < page.slots.length; i++) {
                                if (page.slots[i].screen === modelData.index) list.push(i + 1)
                            }
                            return list
                        }
                        readonly property bool anyRunning: {
                            for (var i = 0; i < page.slots.length; i++) {
                                if (page.slots[i].screen === modelData.index && page.isRunning(i)) return true
                            }
                            return false
                        }
                        readonly property real gap: Style.px(3, page.Window.window)
                        x: layoutArea.offsetX + (modelData.x - layoutArea.bounds.x) * layoutArea.factor + gap
                        y: layoutArea.offsetY + (modelData.y - layoutArea.bounds.y) * layoutArea.factor + gap
                        width: modelData.width * layoutArea.factor - 2 * gap
                        height: modelData.height * layoutArea.factor - 2 * gap
                        radius: Style.px(6, page.Window.window)
                        color: anyRunning ? "#2D4A3B" : streamsHere.length ? "#24364A" : Style.surface
                        border.width: 1
                        border.color: anyRunning ? Style.ok : streamsHere.length ? "#6FA8DC" : Style.outline
                        Column {
                            anchors.centerIn: parent
                            ConsoleText {
                                anchors.horizontalCenter: parent.horizontalCenter
                                role: "heading"
                                text: screenRect.streamsHere.length ? screenRect.streamsHere.join(", ") : "–"
                                color: screenRect.streamsHere.length ? Style.text : Style.disabled
                            }
                            ConsoleText {
                                anchors.horizontalCenter: parent.horizontalCenter
                                role: "caption"
                                text: qsTr("Screen %1").arg(modelData.index)
                            }
                        }
                    }
                }
            }

            // One card per stream.
            // Keyed by count, not by the list: changing a setting replaces the
            // list, which would rebuild every card and fold "More settings".
            Repeater {
                model: page.slots.length
                delegate: Rectangle {
                    id: card
                    readonly property int slot: index
                    readonly property var config: page.slots[slot] || ({})
                    readonly property var screen: page.screenAt(config.screen)
                    readonly property bool active: page.isRunning(slot)
                    readonly property string pairState: page.slotStates[slot] || ""
                    // Stream 1 is this Moonlight's own pairing: pair it if needed, never re-pair it here.
                    readonly property bool canPair: !active && (slot === 0 ? pairState === "unpaired"
                                                                           : ["paired", "unpaired", "error"].indexOf(pairState) >= 0)
                    property bool confirmRepair: false
                    property bool showAdvanced: false
                    property bool customApp: false
                    Layout.fillWidth: true
                    implicitHeight: cardColumn.implicitHeight + 2 * Style.px(16, page.Window.window)
                    radius: Style.px(8, page.Window.window)
                    color: Style.surface
                    border.width: active ? 1 : 0
                    border.color: Style.ok

                    Timer { id: confirmTimer; interval: 4000; onTriggered: card.confirmRepair = false }

                    ColumnLayout {
                        id: cardColumn
                        anchors.fill: parent
                        anchors.margins: Style.px(16, page.Window.window)
                        spacing: Style.px(10, page.Window.window)

                        // Identity, state and actions.
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Style.px(12, page.Window.window)
                            ConsoleText { role: "title"; text: String(card.slot + 1) }
                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 0
                                ConsoleText {
                                    Layout.fillWidth: true
                                    elide: Text.ElideRight
                                    text: card.config.app
                                }
                                ConsoleText {
                                    Layout.fillWidth: true
                                    elide: Text.ElideRight
                                    role: "caption"
                                    text: MultiScreen.deviceName(card.slot)
                                }
                            }
                            ConsoleText { role: "secondary"; color: page.stateColor(card.slot); text: page.stateText(card.slot) }
                            ConsoleButton {
                                text: card.config.muted ? qsTr("Sound off") : qsTr("Sound on")
                                onClicked: {
                                    page.setSlotValue(card.slot, "muted", !card.config.muted)
                                    MultiScreen.setMuted(card.slot, !card.config.muted)
                                }
                            }
                            ConsoleButton {
                                primary: !card.active
                                text: card.active ? qsTr("Stop") : qsTr("Start")
                                enabled: card.active || (card.pairState === "paired" && MultiScreen.pairingSlot < 0)
                                onClicked: {
                                    page.errorText = ""
                                    if (card.active) MultiScreen.stopStream(card.slot)
                                    else MultiScreen.startStream(page.hostAddress, card.slot, card.config)
                                }
                            }
                        }

                        // What to stream where.
                        GridLayout {
                            Layout.fillWidth: true
                            columns: 4
                            columnSpacing: Style.px(12, page.Window.window)
                            rowSpacing: Style.px(8, page.Window.window)
                            enabled: !card.active

                            ConsoleText { role: "secondary"; text: qsTr("App") }
                            RowLayout {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                spacing: Style.px(8, page.Window.window)
                                readonly property var choices: page.appChoices(card.config.app)
                                AutoResizingComboBox {
                                    Layout.fillWidth: true
                                    // The last entry switches to typing a name.
                                    model: parent.choices.concat([qsTr("Other…")])
                                    currentIndex: card.customApp ? parent.choices.length
                                                                 : Math.max(0, parent.choices.indexOf(card.config.app))
                                    onActivated: function(i) {
                                        if (i === parent.choices.length) {
                                            card.customApp = true
                                        } else {
                                            card.customApp = false
                                            page.setSlotValue(card.slot, "app", parent.choices[i])
                                        }
                                    }
                                }
                                ConsoleTextField {
                                    Layout.fillWidth: true
                                    visible: card.customApp
                                    text: card.config.app
                                    placeholderText: qsTr("App name")
                                    onVisibleChanged: if (visible) forceActiveFocus()
                                    onEditingFinished: {
                                        if (text.trim().length && text.trim() !== card.config.app) {
                                            page.setSlotValue(card.slot, "app", text.trim())
                                        }
                                        card.customApp = false
                                    }
                                }
                            }
                            ConsoleText { role: "secondary"; text: qsTr("Screen") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                model: page.screens.map(function(s) { return page.screenLabel(s) })
                                currentIndex: Math.max(0, page.screens.indexOf(card.screen))
                                onActivated: function(i) { page.setSlotValue(card.slot, "screen", page.screens[i].index) }
                            }

                            ConsoleText { role: "secondary"; text: qsTr("Resolution") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                model: page.resolutionChoices.map(function(v) { return page.resolutionLabel(v, card.screen) })
                                currentIndex: Math.max(0, page.resolutionChoices.indexOf(card.config.resolution))
                                onActivated: function(i) { page.setSlotValue(card.slot, "resolution", page.resolutionChoices[i]) }
                            }
                            ConsoleText { role: "secondary"; text: qsTr("Frame rate") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                model: page.fpsChoices.map(function(v) { return page.fpsLabel(v, card.screen) })
                                currentIndex: Math.max(0, page.fpsChoices.indexOf(String(card.config.fps)))
                                onActivated: function(i) { page.setSlotValue(card.slot, "fps", page.fpsChoices[i]) }
                            }

                            ConsoleText { role: "secondary"; text: qsTr("Window") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                model: page.displayModeChoices.map(function(v) { return page.displayModeLabel(v) })
                                currentIndex: Math.max(0, page.displayModeChoices.indexOf(card.config.displayMode))
                                onActivated: function(i) { page.setSlotValue(card.slot, "displayMode", page.displayModeChoices[i]) }
                            }
                            ConsoleCheckBox {
                                Layout.columnSpan: 2
                                Layout.fillWidth: true
                                text: qsTr("Mouse moves freely between screens")
                                checked: card.config.absoluteMouse
                                onToggled: page.setSlotValue(card.slot, "absoluteMouse", checked)
                            }
                        }

                        // Bitrate, codec and the other stream settings.
                        GridLayout {
                            Layout.fillWidth: true
                            visible: card.showAdvanced
                            enabled: !card.active
                            columns: 2
                            columnSpacing: Style.px(24, page.Window.window)
                            rowSpacing: Style.px(8, page.Window.window)

                            RowLayout {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                spacing: Style.px(12, page.Window.window)
                                ConsoleText { Layout.preferredWidth: Style.px(190, page.Window.window); role: "secondary"; text: qsTr("Bitrate") }
                                ConsoleSpinBox {
                                    Layout.fillWidth: true
                                    from: 0
                                    to: 500
                                    stepSize: 5
                                    editable: true
                                    value: card.config.bitrateMbps
                                    textFromValue: function(value) { return value === 0 ? qsTr("Automatic") : qsTr("%1 Mbit/s").arg(value) }
                                    valueFromText: function(text) { return parseInt(text) || 0 }
                                    onValueModified: page.setSlotValue(card.slot, "bitrateMbps", value)
                                }
                            }

                            Repeater {
                                model: page.advancedOptions
                                delegate: RowLayout {
                                    Layout.fillWidth: true
                                    Layout.preferredWidth: 1
                                    spacing: Style.px(12, page.Window.window)
                                    ConsoleText { Layout.preferredWidth: Style.px(190, page.Window.window); role: "secondary"; text: modelData.label }
                                    AutoResizingComboBox {
                                        Layout.fillWidth: true
                                        model: modelData.values.map(function(v) { return page.valueLabel(v) })
                                        currentIndex: Math.max(0, modelData.values.indexOf(card.config[modelData.key] || "settings"))
                                        onActivated: function(i) { page.setSlotValue(card.slot, modelData.key, modelData.values[i]) }
                                    }
                                }
                            }
                        }

                        // Pairing and the stream's full settings.
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Style.px(12, page.Window.window)
                            ConsoleText {
                                Layout.fillWidth: true
                                role: "caption"
                                wrapMode: Text.Wrap
                                text: card.active ? qsTr("Changes apply the next time this stream starts; sound switches right away.")
                                      : card.confirmRepair ? qsTr("This stream gets a new client identity and pairs again. Remove the old \"%1\" entry in Vibepollo under Devices afterwards.").arg(MultiScreen.deviceName(card.slot))
                                      : qsTr("More settings: bitrate, codec, HDR and more for this stream. All settings: every other Moonlight setting.")
                            }
                            ConsoleButton {
                                text: card.showAdvanced ? qsTr("Fewer settings") : qsTr("More settings")
                                onClicked: card.showAdvanced = !card.showAdvanced
                            }
                            ConsoleButton {
                                text: qsTr("All settings…")
                                // Stream 1 uses this Moonlight's own settings.
                                onClicked: {
                                    if (card.slot === 0 && typeof window !== "undefined") window.openSettings()
                                    else MultiScreen.openSlotSettings(card.slot)
                                }
                            }
                            ConsoleButton {
                                visible: card.canPair
                                enabled: MultiScreen.pairingSlot < 0
                                text: card.pairState === "unpaired" ? qsTr("Pair")
                                      : card.confirmRepair ? qsTr("Really pair again?") : qsTr("Pair again")
                                onClicked: {
                                    page.errorText = ""
                                    if (card.pairState === "unpaired") {
                                        MultiScreen.pairSlot(page.hostAddress, card.slot)
                                    } else if (!card.confirmRepair) {
                                        card.confirmRepair = true
                                        confirmTimer.restart()
                                    } else {
                                        card.confirmRepair = false
                                        MultiScreen.repairSlot(page.hostAddress, card.slot)
                                    }
                                }
                            }
                        }
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Style.px(12, page.Window.window)
                ConsoleButton {
                    text: qsTr("Add stream")
                    onClicked: page.addSlot()
                }
                ConsoleButton {
                    text: qsTr("Remove last stream")
                    enabled: page.slots.length > 1 && !page.isRunning(page.slots.length - 1)
                    onClicked: page.removeLastSlot()
                }
                Item { Layout.fillWidth: true }
            }

            ConsoleText {
                Layout.fillWidth: true
                visible: page.errorText.length > 0
                role: "secondary"
                color: Style.error
                wrapMode: Text.Wrap
                text: page.errorText
            }

            ConsoleText {
                Layout.fillWidth: true
                visible: MultiScreen.pairingSlot >= 0
                role: "secondary"
                wrapMode: Text.Wrap
                text: qsTr("A Moonlight window shows the PIN for stream %1. Enter it in the Vibepollo web interface.")
                      .arg(MultiScreen.pairingSlot + 1)
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "caption"
                color: Style.warning
                wrapMode: Text.Wrap
                text: qsTr("Vibepollo lets newly paired devices only watch. After pairing, open Devices in the Vibepollo web interface and give every \"%1\" device the Launch permission and mouse and keyboard input, or the extra screens fail with error 409.")
                      .arg(MultiScreen.deviceName(1).replace(/\d+$/, "…"))
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "caption"
                wrapMode: Text.Wrap
                text: qsTr("Scaling: each stream is its own device in Vibepollo (named as shown on its card). Set its scale under Devices with the dd_virtual_display_scale override, or in Windows display settings while it streams; Vibepollo keeps the choice. Arrange the displays under Devices → Arrange client displays.")
            }
        }
    }
}
