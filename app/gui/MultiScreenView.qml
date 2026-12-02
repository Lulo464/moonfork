import QtQuick 2.9
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.3
import QtQuick.Window 2.2

import MultiScreen 1.0
import "ConsoleStyle.js" as Style

// Control panel for streaming one Vibepollo host across several screens.
// Left: the client's screens and one row per stream to start, stop and mute
// it. Right: the selected stream's settings in tabs. The streams run as
// separate Moonlight windows and end when this window closes.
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
    // The stream whose settings the right side shows, and its open tab.
    property int selectedSlot: 0
    property string tab: "general"
    property bool confirmRepair: false
    property bool customApp: false
    // PIN shown while stream 1 pairs by hand (MultiScreen.pairMainWithPin).
    property string mainPin: ""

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
        // Take over from another Moonlight device: the pairing service
        // disables the other devices' displays and sets this arrangement.
        MultiScreen.checkIn(hostAddress, hostUuid, "", slots)
    }

    function refresh() { MultiScreen.checkSlots(hostAddress, slots.length) }
    function save() { MultiScreen.saveSlots(hostUuid, slots) }
    function isRunning(slot) { return running[slot] === true }

    // Live figures of the running streams, refreshed every second.
    property var live: ({})
    Timer {
        interval: 1000
        repeat: true
        running: page.visible && page.running.some(function(r) { return r === true })
        triggeredOnStart: true
        onTriggered: {
            var next = {}
            for (var i = 0; i < page.slots.length; i++) {
                if (page.isRunning(i)) next[i] = MultiScreen.liveStats(i)
            }
            page.live = next
        }
    }
    function liveOf(slot) { var l = live[slot]; return l && l.fps !== undefined ? l : null }
    // "144 FPS · 38 Mbit/s" for the stream list.
    function liveText(slot) {
        var l = liveOf(slot)
        if (!l) return ""
        return qsTr("%1 FPS · %2 Mbit/s").arg(Math.round(l.fps)).arg(Math.round(l.mbps))
    }
    // The header's longer form.
    function liveDetails(slot) {
        var l = liveOf(slot)
        if (!l) return ""
        return qsTr("%1 of %2 FPS · %3 Mbit/s · network %4 ms · decoding %5 ms · %6% dropped")
            .arg(Math.round(l.fps)).arg(Math.round(l.targetFps)).arg(l.mbps.toFixed(1))
            .arg(Math.round(l.rttMs)).arg(l.decodeMs.toFixed(1)).arg(l.droppedPercent.toFixed(1))
    }
    // Below 90 % of the frame rate asked for, or more than 2 % dropped.
    function liveWorse(slot) {
        var l = liveOf(slot)
        return !!l && ((l.targetFps > 0 && l.fps < 0.9 * l.targetFps) || l.droppedPercent > 2)
    }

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
        if (selectedSlot >= slots.length) selectedSlot = slots.length - 1
        save()
        refresh()
    }

    function selectSlot(slot) {
        selectedSlot = slot
        confirmRepair = false
        customApp = false
    }

    function toggleRun(slot) {
        errorText = ""
        if (isRunning(slot)) MultiScreen.stopStream(slot)
        else MultiScreen.startStream(hostAddress, slot, slots[slot])
    }

    function toggleMute(slot) {
        var muted = !slots[slot].muted
        setSlotValue(slot, "muted", muted)
        MultiScreen.setMuted(slot, muted)
    }

    function canStart(slot) {
        return isRunning(slot) || (slotStates[slot] === "paired" && MultiScreen.pairingSlot < 0)
    }

    function modeText(slot) {
        var config = slots[slot] || {}
        var screen = screenAt(config.screen)
        var res = config.resolution === "native" ? (screen ? screen.pixelWidth + "×" + screen.pixelHeight : "")
                : config.resolution === "settings" ? qsTr("own settings") : String(config.resolution).replace("x", "×")
        var fps = config.fps === "native" ? (screen ? screen.refreshRate + " Hz" : "")
                : config.fps === "settings" ? "" : config.fps + " FPS"
        return [res, fps].filter(function(v) { return v.length > 0 }).join(" · ")
    }

    function screenShort(slot) {
        var config = slots[slot] || {}
        return config.screen >= 0 ? qsTr("Screen %1").arg(config.screen + 1) : qsTr("No screen")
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
        return qsTr("Screen %1: %2 (%3×%4, %5 Hz)").arg(screen.index + 1).arg(label)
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
        function onPairingFinished(slot) { if (slot === 0) page.mainPin = ""; page.refresh() }
        function onAutoPairFinished(error) { page.refresh() }
        function onStreamFailed(slot, message) { page.errorText = qsTr("Stream %1: %2").arg(slot + 1).arg(message) }
        // Shortcuts in a stream window.
        function onSoundRequested(slot) {
            // Sound on this stream only.
            for (var i = 0; i < page.slots.length; i++) {
                page.setSlotValue(i, "muted", i !== slot)
                MultiScreen.setMuted(i, i !== slot)
            }
        }
        function onRestartRequested(slot) {
            page.restarting = page.restarting.concat([slot])
            MultiScreen.stopStream(slot)
        }
        function onStreamFinished(slot, exitCode) {
            var i = page.restarting.indexOf(slot)
            if (i < 0) return
            page.restarting = page.restarting.filter(function(s) { return s !== slot })
            MultiScreen.startStream(page.hostAddress, slot, page.slots[slot])
        }
        function onPanelRequested() {
            var w = page.Window.window
            if (!w) return
            if (w.visibility === Window.Minimized) w.showNormal()
            w.raise()
            w.requestActivate()
        }
    }
    // Streams to start again once they ended (Ctrl+Alt+Shift+R).
    property var restarting: []


    // ---- Small building blocks -------------------------------------------

    // Label and one-line explanation on the left of a settings row.
    component RowLabel: ColumnLayout {
        property string label
        property string hint
        Layout.fillWidth: true
        Layout.preferredWidth: 1
        spacing: Style.px(2, Window.window)
        ConsoleText { Layout.fillWidth: true; text: parent.label; font.weight: Font.Medium; elide: Text.ElideRight }
        ConsoleText { Layout.fillWidth: true; visible: parent.hint.length > 0; text: parent.hint; role: "caption"; wrapMode: Text.Wrap }
    }

    // A row of buttons of which one is chosen (Settings / On / Off).
    component Segmented: Rectangle {
        id: segmented
        property var values: []
        property var labels: []
        property var current
        signal picked(var value)
        implicitHeight: Style.px(44, Window.window)
        implicitWidth: Style.px(340, Window.window)
        radius: Style.px(8, Window.window)
        color: Style.raised
        RowLayout {
            anchors.fill: parent
            anchors.margins: Style.px(4, Window.window)
            spacing: Style.px(4, Window.window)
            Repeater {
                model: segmented.values.length
                delegate: Button {
                    id: segmentButton
                    readonly property bool chosen: segmented.values[index] === segmented.current
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    hoverEnabled: true
                    text: segmented.labels[index]
                    onClicked: segmented.picked(segmented.values[index])
                    background: Rectangle {
                        radius: Style.px(6, Window.window)
                        color: segmentButton.chosen ? Style.control : segmentButton.hovered ? "#22262E" : "transparent"
                        ConsoleFocus { focused: segmentButton.activeFocus; radius: parent.radius }
                    }
                    contentItem: ConsoleText {
                        text: segmentButton.text
                        role: "secondary"
                        color: segmentButton.chosen ? Style.text : Style.muted
                        font.weight: Font.Medium
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                    }
                }
            }
        }
    }

    // Choice row: label plus a dropdown of values shown by their labels.
    component ChoiceRow: GridLayout {
        id: choiceRow
        property string label
        property string hint
        property var values: []
        property var labels: []
        property var current
        signal picked(var value)
        // Narrow panel: the dropdown goes under the label.
        readonly property bool stacked: width < Style.px(340 + 280, Window.window)
        columns: stacked ? 1 : 2
        Layout.fillWidth: true
        Layout.minimumHeight: Style.px(64, Window.window)
        columnSpacing: Style.px(16, Window.window)
        rowSpacing: Style.px(6, Window.window)
        RowLabel { label: choiceRow.label; hint: choiceRow.hint }
        AutoResizingComboBox {
            Layout.preferredWidth: Math.min(Style.px(340, Window.window), choiceRow.width)
            Layout.minimumWidth: Math.min(Style.px(340, Window.window), choiceRow.width)
            Layout.maximumWidth: Math.min(Style.px(340, Window.window), choiceRow.width)
            Layout.bottomMargin: choiceRow.stacked ? Style.px(8, Window.window) : 0
            model: choiceRow.labels
            currentIndex: Math.max(0, choiceRow.values.indexOf(choiceRow.current))
            onActivated: function(i) { choiceRow.picked(choiceRow.values[i]) }
        }
    }

    // Row with a fixed set of choices (for example On/Off) shown side by
    // side. Anchored rather than a RowLayout: in a RowLayout the control kept
    // a stale vertical position from the first layout pass and vanished.
    component ToggleRow: Item {
        id: toggleRow
        property string label
        property string hint
        property var values: []
        property var labels: []
        property var current
        signal picked(var value)
        Layout.fillWidth: true
        // Narrow panel: the choices go under the label.
        readonly property bool stacked: width < Style.px(340 + 280, Window.window)
        readonly property real pad: Style.px(8, Window.window)
        implicitHeight: stacked ? toggleLabel.implicitHeight + toggleControl.height + 3 * pad
                                : Math.max(Style.px(64, Window.window), toggleLabel.implicitHeight + 2 * pad)
        RowLabel {
            id: toggleLabel
            x: 0
            width: toggleRow.stacked ? toggleRow.width : toggleRow.width - toggleControl.width - Style.px(16, Window.window)
            y: toggleRow.stacked ? toggleRow.pad : (toggleRow.height - height) / 2
            label: toggleRow.label
            hint: toggleRow.hint
        }
        Segmented {
            id: toggleControl
            x: toggleRow.stacked ? 0 : toggleRow.width - width
            y: toggleRow.stacked ? toggleLabel.y + toggleLabel.height + toggleRow.pad : (toggleRow.height - height) / 2
            width: Math.min(Style.px(340, Window.window), toggleRow.width)
            height: Style.px(44, Window.window)
            values: toggleRow.values
            labels: toggleRow.labels
            current: toggleRow.current
            onPicked: function(value) { toggleRow.picked(value) }
        }
    }

    // Label on the left, buttons and fields on the right. Anchored for the
    // same reason as ToggleRow.
    component ActionRow: Item {
        id: actionRow
        property string label
        property string hint
        default property alias controls: actionControls.data
        Layout.fillWidth: true
        // Narrow panel: the buttons go under the label.
        readonly property bool stacked: width < actionControls.implicitWidth + Style.px(280, Window.window)
        readonly property real pad: Style.px(8, Window.window)
        implicitHeight: stacked ? actionLabel.implicitHeight + actionControls.implicitHeight + 3 * pad
                                : Math.max(Style.px(64, Window.window), actionLabel.implicitHeight + 2 * pad,
                                           actionControls.implicitHeight + 2 * pad)
        RowLabel {
            id: actionLabel
            x: 0
            width: actionRow.stacked ? actionRow.width : actionRow.width - actionControls.implicitWidth - Style.px(16, Window.window)
            y: actionRow.stacked ? actionRow.pad : (actionRow.height - height) / 2
            label: actionRow.label
            hint: actionRow.hint
        }
        Row {
            id: actionControls
            x: actionRow.stacked ? 0 : actionRow.width - implicitWidth
            y: actionRow.stacked ? actionLabel.y + actionLabel.height + actionRow.pad : (actionRow.height - implicitHeight) / 2
            spacing: Style.px(12, Window.window)
        }
    }

    // On/off row with "from this stream's settings" as a third choice.
    component SwitchRow: ToggleRow {
        property string key
        // The panel; inline components cannot see its id.
        property var owner
        values: ["settings", "on", "off"]
        labels: [qsTr("Settings"), qsTr("On"), qsTr("Off")]
        current: owner ? (owner.selectedConfig[key] || "settings") : "settings"
        onPicked: function(value) { owner.setSlotValue(owner.selectedSlot, key, value) }
    }

    component Divider: Rectangle { Layout.fillWidth: true; implicitHeight: 1; color: Style.raised }

    // Loudspeaker, crossed out when muted.
    component SpeakerIcon: Canvas {
        property bool muted: false
        implicitWidth: Style.px(22, Window.window)
        implicitHeight: implicitWidth
        onMutedChanged: requestPaint()
        onWidthChanged: requestPaint()
        onPaint: {
            var c = getContext("2d"); c.reset()
            var u = width / 24
            c.lineWidth = 2 * u; c.lineJoin = "round"; c.lineCap = "round"
            c.strokeStyle = muted ? Style.caption : Style.text
            c.beginPath(); c.moveTo(11*u,5*u); c.lineTo(6*u,9*u); c.lineTo(2*u,9*u); c.lineTo(2*u,15*u)
            c.lineTo(6*u,15*u); c.lineTo(11*u,19*u); c.closePath(); c.stroke()
            c.beginPath()
            if (muted) { c.moveTo(16*u,9*u); c.lineTo(22*u,15*u); c.moveTo(22*u,9*u); c.lineTo(16*u,15*u) }
            else { c.arc(14*u,12*u,4*u,-Math.PI/3,Math.PI/3); c.moveTo(16*u,5.5*u); c.arc(14*u,12*u,8*u,-Math.PI/3,Math.PI/3) }
            c.stroke()
        }
    }

    component Badge: Rectangle {
        property int slot: 0
        implicitWidth: Style.px(40, Window.window)
        implicitHeight: implicitWidth
        radius: Style.px(8, Window.window)
        color: slot === 0 ? "#2D4A3B" : "#24364A"
        ConsoleText { anchors.centerIn: parent; text: String(parent.slot + 1); role: "heading"; font.weight: Font.Bold }
    }

    component StartButton: ConsoleButton {
        property bool running: false
        primary: !running
        text: running ? qsTr("Stop") : qsTr("Start")
    }

    readonly property var selectedConfig: slots[selectedSlot] || ({})
    readonly property var selectedScreen: screenAt(selectedConfig.screen)
    readonly property string selectedPairState: slotStates[selectedSlot] || ""

    ConsoleBackdrop { anchors.fill: parent; z: -1 }

    ColumnLayout {
        anchors.fill: parent
        anchors.topMargin: Style.px(72, Window.window)
        anchors.leftMargin: Style.px(40, Window.window)
        anchors.rightMargin: Style.px(40, Window.window)
        anchors.bottomMargin: Style.px(16, Window.window)
        spacing: Style.px(16, Window.window)

        // ---- Page header ------------------------------------------------
        RowLayout {
            Layout.fillWidth: true
            spacing: Style.px(16, Window.window)
            ConsoleButton {
                text: "‹"
                Accessible.name: qsTr("Back to the PCs")
                implicitWidth: Style.px(44, Window.window)
                onClicked: if (typeof stackView !== "undefined") stackView.pop()
            }
            ColumnLayout {
                Layout.fillWidth: true
                spacing: Style.px(2, Window.window)
                ConsoleText { role: "title"; text: qsTr("Multiple screens") }
                ConsoleText {
                    role: "secondary"
                    text: qsTr("%1 · %2 streams · %3 running").arg(page.hostName).arg(page.slots.length).arg(page.runningCount)
                }
            }
            Item { Layout.fillWidth: true }
            ConsoleButton {
                text: qsTr("Check again")
                enabled: !page.checking && MultiScreen.pairingSlot < 0
                onClicked: page.refresh()
            }
            // One after another, each only once the previous shows a picture.
            ConsoleButton {
                text: MultiScreen.startingAll ? qsTr("Cancel start") : qsTr("Start all")
                enabled: MultiScreen.startingAll || (page.runningCount < page.slots.length && MultiScreen.pairingSlot < 0
                                                     && !MultiScreen.autoPairing)
                onClicked: {
                    if (MultiScreen.startingAll) {
                        MultiScreen.cancelStartAll()
                        return
                    }
                    page.errorText = ""
                    MultiScreen.startAll(page.hostAddress, page.slots)
                }
            }
            ConsoleButton {
                text: qsTr("Stop all")
                enabled: page.runningCount > 0
                onClicked: { MultiScreen.cancelStartAll(); MultiScreen.stopAll() }
            }
        }

        ConsoleText {
            Layout.fillWidth: true
            visible: MultiScreen.startAllStatus.length > 0
            role: "secondary"
            color: MultiScreen.startingAll ? Style.text : Style.muted
            wrapMode: Text.Wrap
            text: MultiScreen.startAllStatus
        }

        ConsoleText {
            Layout.fillWidth: true
            visible: page.errorText.length > 0
            role: "secondary"
            color: Style.error
            wrapMode: Text.Wrap
            text: page.errorText
        }

        // ---- Body: streams left, settings right --------------------------
        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: Style.px(24, Window.window)

            // Left: screen map and stream rows.
            Flickable {
                // Narrower on a small window, so the settings keep their room.
                Layout.preferredWidth: Math.max(Style.px(260, Window.window),
                                                Math.min(Style.px(420, Window.window), page.width * 0.34))
                Layout.fillHeight: true
                contentHeight: leftColumn.implicitHeight
                clip: true
                boundsBehavior: Flickable.StopAtBounds
                ScrollBar.vertical: ScrollBar { }

                ColumnLayout {
                    id: leftColumn
                    width: parent.width
                    spacing: Style.px(12, Window.window)

                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: mapColumn.implicitHeight + 2 * Style.px(16, Window.window)
                        radius: Style.px(12, Window.window)
                        color: Style.surface
                        ColumnLayout {
                            id: mapColumn
                            anchors.fill: parent
                            anchors.margins: Style.px(16, Window.window)
                            spacing: Style.px(10, Window.window)
                            ConsoleText { text: qsTr("YOUR SCREENS"); role: "caption"; font.weight: Font.DemiBold; font.letterSpacing: 1 }
                            Item {
                                id: layoutArea
                                Layout.fillWidth: true
                                Layout.preferredHeight: Style.px(130, Window.window)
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
                                    delegate: Button {
                                        id: screenButton
                                        readonly property int firstSlot: {
                                            for (var i = 0; i < page.slots.length; i++) {
                                                if (page.slots[i].screen === modelData.index) return i
                                            }
                                            return -1
                                        }
                                        readonly property bool live: firstSlot >= 0 && page.isRunning(firstSlot)
                                        readonly property real gap: Style.px(3, Window.window)
                                        x: layoutArea.offsetX + (modelData.x - layoutArea.bounds.x) * layoutArea.factor + gap
                                        y: layoutArea.offsetY + (modelData.y - layoutArea.bounds.y) * layoutArea.factor + gap
                                        width: modelData.width * layoutArea.factor - 2 * gap
                                        height: modelData.height * layoutArea.factor - 2 * gap
                                        hoverEnabled: true
                                        Accessible.name: qsTr("Screen %1").arg(modelData.index + 1)
                                        onClicked: if (firstSlot >= 0) page.selectSlot(firstSlot)
                                        background: Rectangle {
                                            radius: Style.px(6, Window.window)
                                            color: screenButton.live ? "#2D4A3B" : screenButton.firstSlot >= 0 ? "#24364A" : Style.raised
                                            border.width: screenButton.firstSlot === page.selectedSlot && screenButton.firstSlot >= 0 ? 2 : 1
                                            border.color: screenButton.firstSlot === page.selectedSlot && screenButton.firstSlot >= 0 ? Style.text
                                                        : screenButton.live ? Style.ok : screenButton.firstSlot >= 0 ? "#6FA8DC" : Style.outline
                                        }
                                        contentItem: Column {
                                            ConsoleText {
                                                anchors.horizontalCenter: parent.horizontalCenter
                                                role: "heading"
                                                text: screenButton.firstSlot >= 0 ? String(screenButton.firstSlot + 1) : "–"
                                                color: screenButton.firstSlot >= 0 ? Style.text : Style.disabled
                                            }
                                            ConsoleText {
                                                anchors.horizontalCenter: parent.horizontalCenter
                                                role: "caption"
                                                text: qsTr("Screen %1").arg(modelData.index + 1)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // One compact row per stream.
                    Repeater {
                        model: page.slots.length
                        delegate: Rectangle {
                            id: streamRow
                            readonly property int slot: index
                            readonly property var config: page.slots[slot] || ({})
                            readonly property bool active: page.isRunning(slot)
                            Layout.fillWidth: true
                            implicitHeight: rowLayout.implicitHeight + 2 * Style.px(12, Window.window)
                            radius: Style.px(12, Window.window)
                            color: Style.surface
                            border.width: 2
                            border.color: page.selectedSlot === slot ? "#6FA8DC" : "transparent"

                            MouseArea { anchors.fill: parent; onClicked: page.selectSlot(streamRow.slot) }

                            RowLayout {
                                id: rowLayout
                                anchors.fill: parent
                                anchors.margins: Style.px(12, Window.window)
                                spacing: Style.px(10, Window.window)
                                Badge { slot: streamRow.slot }
                                ColumnLayout {
                                    Layout.fillWidth: true
                                    Layout.minimumWidth: 0
                                    spacing: 0
                                    ConsoleText { Layout.fillWidth: true; text: streamRow.config.app || ""; font.weight: Font.DemiBold; elide: Text.ElideRight }
                                    ConsoleText {
                                        Layout.fillWidth: true
                                        role: "caption"
                                        elide: Text.ElideRight
                                        // Running: the live figures, amber when they fall short.
                                        color: page.liveWorse(streamRow.slot) ? Style.warning : Style.caption
                                        text: page.liveText(streamRow.slot) || page.screenShort(streamRow.slot) + " · " + page.modeText(streamRow.slot)
                                    }
                                    ConsoleText {
                                        // Elided like the lines above, so the buttons keep their room.
                                        Layout.fillWidth: true
                                        elide: Text.ElideRight
                                        role: "caption"
                                        font.weight: Font.DemiBold
                                        color: page.stateColor(streamRow.slot)
                                        text: (streamRow.active ? "● " : "○ ") + page.stateText(streamRow.slot)
                                    }
                                }
                                Button {
                                    id: muteButton
                                    implicitWidth: Style.px(44, Window.window)
                                    implicitHeight: implicitWidth
                                    hoverEnabled: true
                                    Accessible.name: streamRow.config.muted ? qsTr("Sound on") : qsTr("Sound off")
                                    onClicked: page.toggleMute(streamRow.slot)
                                    background: Rectangle {
                                        radius: Style.px(8, Window.window)
                                        color: muteButton.hovered ? Style.control : Style.raised
                                        ConsoleFocus { focused: muteButton.activeFocus; radius: parent.radius }
                                    }
                                    contentItem: Item { SpeakerIcon { anchors.centerIn: parent; muted: !!streamRow.config.muted } }
                                }
                                StartButton {
                                    running: streamRow.active
                                    enabled: page.canStart(streamRow.slot)
                                    onClicked: page.toggleRun(streamRow.slot)
                                }
                            }
                        }
                    }

                    GridLayout {
                        id: slotButtons
                        Layout.fillWidth: true
                        // Side by side when both labels fit, else one under the other.
                        columns: width >= addSlotButton.implicitWidth + removeSlotButton.implicitWidth + columnSpacing ? 2 : 1
                        columnSpacing: Style.px(8, Window.window)
                        rowSpacing: Style.px(8, Window.window)
                        ConsoleButton { id: addSlotButton; Layout.fillWidth: true; text: qsTr("+ Add stream"); onClicked: { page.addSlot(); page.selectSlot(page.slots.length - 1) } }
                        ConsoleButton {
                            id: removeSlotButton
                            Layout.fillWidth: true
                            text: qsTr("Remove last")
                            enabled: page.slots.length > 1 && !page.isRunning(page.slots.length - 1)
                            onClicked: page.removeLastSlot()
                        }
                    }

                    // Which Moonlight device is in use (see MultiScreen.checkIn).
                    Rectangle {
                        Layout.fillWidth: true
                        visible: MultiScreen.deviceStatus.length > 0
                        implicitHeight: deviceText.implicitHeight + 2 * Style.px(14, Window.window)
                        radius: Style.px(12, Window.window)
                        color: Style.surface
                        border.width: MultiScreen.deviceState === "switched" ? 1 : 0
                        border.color: Style.ok
                        Rectangle {
                            id: deviceDot
                            width: Style.px(10, Window.window)
                            height: width
                            radius: width / 2
                            anchors.left: parent.left
                            anchors.leftMargin: Style.px(14, Window.window)
                            anchors.top: parent.top
                            anchors.topMargin: Style.px(18, Window.window)
                            color: MultiScreen.deviceState === "active" || MultiScreen.deviceState === "switched" ? Style.ok
                                 : MultiScreen.deviceState === "error" || MultiScreen.deviceState === "busy" ? Style.error : Style.warning
                        }
                        ColumnLayout {
                            id: deviceText
                            anchors.left: deviceDot.right
                            anchors.leftMargin: Style.px(10, Window.window)
                            anchors.right: parent.right
                            anchors.rightMargin: Style.px(14, Window.window)
                            anchors.verticalCenter: parent.verticalCenter
                            spacing: Style.px(8, Window.window)
                            ConsoleText {
                                Layout.fillWidth: true
                                role: "caption"
                                wrapMode: Text.Wrap
                                text: MultiScreen.deviceStatus
                            }
                            // Another device streams: take over on purpose only.
                            ConsoleButton {
                                visible: MultiScreen.deviceState === "busy"
                                text: qsTr("Take over")
                                onClicked: MultiScreen.checkIn(page.hostAddress, page.hostUuid, "", page.slots, true)
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: tipText.implicitHeight + 2 * Style.px(14, Window.window)
                        radius: Style.px(12, Window.window)
                        color: Style.surface
                        ConsoleText {
                            id: tipText
                            anchors.fill: parent
                            anchors.margins: Style.px(14, Window.window)
                            role: "caption"
                            wrapMode: Text.Wrap
                            text: qsTr("Tip: start the streams one after another – stream 1 first, the next once it shows a picture.")
                        }
                    }

                    // Shortcuts in a stream window (Session::requestPanelAction).
                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: keysText.implicitHeight + 2 * Style.px(14, Window.window)
                        radius: Style.px(12, Window.window)
                        color: Style.surface
                        ConsoleText {
                            id: keysText
                            anchors.fill: parent
                            anchors.margins: Style.px(14, Window.window)
                            role: "caption"
                            wrapMode: Text.Wrap
                            textFormat: Text.StyledText
                            text: qsTr("<b>In a stream</b>, Ctrl+Alt+Shift with:<br>A – end all streams<br>T – sound on this screen<br>R – reconnect this stream<br>P – show this panel<br>1–9 – mouse to screen 1–9<br>Q – end this stream · Z – release the mouse")
                        }
                    }
                }
            }

            // Right: the selected stream.
            Rectangle {
                Layout.fillWidth: true
                Layout.fillHeight: true
                radius: Style.px(12, Window.window)
                color: Style.surface

                ColumnLayout {
                    anchors.fill: parent
                    spacing: 0

                    // Selected stream header.
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.margins: Style.px(20, Window.window)
                        spacing: Style.px(14, Window.window)
                        Badge { slot: page.selectedSlot }
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: Style.px(2, Window.window)
                            ConsoleText { Layout.fillWidth: true; role: "heading"; text: page.selectedConfig.app || ""; elide: Text.ElideRight }
                            ConsoleText {
                                Layout.fillWidth: true
                                role: "caption"
                                elide: Text.ElideRight
                                color: page.liveWorse(page.selectedSlot) ? Style.warning : Style.caption
                                text: page.liveDetails(page.selectedSlot) || page.screenLabel(page.selectedScreen) + " · " + MultiScreen.deviceName(page.selectedSlot)
                            }
                        }
                        ConsoleText {
                            // The stream list shows the state too; a narrow header drops it.
                            // (The page's width, not the row's: a layout child must not
                            // hide itself by the layout's own size.)
                            visible: page.width > Style.px(1120, Window.window)
                            role: "secondary"
                            font.weight: Font.DemiBold
                            color: page.stateColor(page.selectedSlot)
                            text: page.stateText(page.selectedSlot)
                        }
                        ConsoleButton {
                            text: page.selectedConfig.muted ? qsTr("Sound off") : qsTr("Sound on")
                            onClicked: page.toggleMute(page.selectedSlot)
                        }
                        StartButton {
                            running: page.isRunning(page.selectedSlot)
                            enabled: page.canStart(page.selectedSlot)
                            onClicked: page.toggleRun(page.selectedSlot)
                        }
                    }
                    Divider {}

                    // Tabs.
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Style.px(20, Window.window)
                        Layout.rightMargin: Style.px(20, Window.window)
                        spacing: Style.px(4, Window.window)
                        Repeater {
                            model: [
                                { "id": "general", "label": qsTr("General") },
                                { "id": "video", "label": qsTr("Picture") },
                                { "id": "audio", "label": qsTr("Sound & input") },
                                { "id": "pairing", "label": qsTr("Pairing") }
                            ]
                            delegate: Button {
                                id: tabButton
                                readonly property bool current: page.tab === modelData.id
                                implicitHeight: Style.px(48, Window.window)
                                hoverEnabled: true
                                text: modelData.label
                                onClicked: page.tab = modelData.id
                                background: Rectangle {
                                    color: "transparent"
                                    Rectangle {
                                        anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
                                        height: 2
                                        color: tabButton.current ? "#6FA8DC" : "transparent"
                                    }
                                    ConsoleFocus { focused: tabButton.activeFocus; radius: Style.px(4, Window.window) }
                                }
                                contentItem: ConsoleText {
                                    text: tabButton.text
                                    font.weight: Font.DemiBold
                                    color: tabButton.current ? Style.text : tabButton.hovered ? Style.muted : Style.caption
                                    leftPadding: Style.px(12, Window.window)
                                    rightPadding: Style.px(12, Window.window)
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }
                        }
                        Item { Layout.fillWidth: true }
                    }
                    Divider {}

                    // Tab content.
                    Flickable {
                        id: settingsFlick
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        contentHeight: settingsColumn.implicitHeight + Style.px(24, Window.window)
                        clip: true
                        boundsBehavior: Flickable.StopAtBounds
                        ScrollBar.vertical: ScrollBar { }

                        ColumnLayout {
                            id: settingsColumn
                            x: Style.px(24, Window.window)
                            width: settingsFlick.width - 2 * x
                            spacing: 0

                            Rectangle {
                                Layout.fillWidth: true
                                Layout.topMargin: Style.px(12, Window.window)
                                visible: page.isRunning(page.selectedSlot) && page.tab !== "pairing"
                                implicitHeight: runningNote.implicitHeight + 2 * Style.px(10, Window.window)
                                radius: Style.px(8, Window.window)
                                color: Style.raised
                                ConsoleText {
                                    id: runningNote
                                    anchors.fill: parent
                                    anchors.margins: Style.px(10, Window.window)
                                    role: "caption"
                                    wrapMode: Text.Wrap
                                    text: qsTr("The stream is running – changes apply the next time it starts. Sound switches right away.")
                                }
                            }

                            // General
                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: page.tab === "general"
                                enabled: !page.isRunning(page.selectedSlot)
                                spacing: 0

                                RowLayout {
                                    Layout.fillWidth: true
                                    Layout.minimumHeight: Style.px(64, Window.window)
                                    spacing: Style.px(16, Window.window)
                                    RowLabel { label: qsTr("App"); hint: qsTr("What runs on this screen") }
                                    ColumnLayout {
                                        Layout.preferredWidth: Style.px(340, Window.window)
                                        Layout.minimumWidth: Style.px(340, Window.window)
                                        Layout.maximumWidth: Style.px(340, Window.window)
                                        spacing: Style.px(6, Window.window)
                                        readonly property var choices: page.appChoices(page.selectedConfig.app)
                                        AutoResizingComboBox {
                                            Layout.fillWidth: true
                                            model: parent.choices.concat([qsTr("Other…")])
                                            currentIndex: page.customApp ? parent.choices.length
                                                                         : Math.max(0, parent.choices.indexOf(page.selectedConfig.app))
                                            onActivated: function(i) {
                                                if (i === parent.choices.length) {
                                                    page.customApp = true
                                                } else {
                                                    page.customApp = false
                                                    page.setSlotValue(page.selectedSlot, "app", parent.choices[i])
                                                }
                                            }
                                        }
                                        ConsoleTextField {
                                            Layout.fillWidth: true
                                            visible: page.customApp
                                            text: page.selectedConfig.app || ""
                                            placeholderText: qsTr("App name")
                                            onVisibleChanged: if (visible) forceActiveFocus()
                                            onEditingFinished: {
                                                if (text.trim().length && text.trim() !== page.selectedConfig.app) {
                                                    page.setSlotValue(page.selectedSlot, "app", text.trim())
                                                }
                                                page.customApp = false
                                            }
                                        }
                                    }
                                }
                                Divider {}
                                ChoiceRow {
                                    label: qsTr("Screen")
                                    hint: qsTr("Where the stream window opens")
                                    values: page.screens.map(function(s) { return s.index })
                                    labels: page.screens.map(function(s) { return page.screenLabel(s) })
                                    current: page.selectedConfig.screen
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "screen", value) }
                                }
                                Divider {}
                                ChoiceRow {
                                    label: qsTr("Window")
                                    hint: qsTr("Borderless lets the mouse move between screens")
                                    values: page.displayModeChoices
                                    labels: page.displayModeChoices.map(function(v) { return page.displayModeLabel(v) })
                                    current: page.selectedConfig.displayMode
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "displayMode", value) }
                                }
                                Divider {}
                                ToggleRow {
                                    label: qsTr("Move the mouse freely")
                                    hint: qsTr("Off for games that capture the mouse")
                                    values: [true, false]
                                    labels: [qsTr("On"), qsTr("Off")]
                                    current: page.selectedConfig.absoluteMouse !== false
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "absoluteMouse", value) }
                                }
                            }

                            // Picture
                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: page.tab === "video"
                                enabled: !page.isRunning(page.selectedSlot)
                                spacing: 0
                                ChoiceRow {
                                    label: qsTr("Resolution")
                                    hint: qsTr("The host creates a matching screen")
                                    values: page.resolutionChoices
                                    labels: page.resolutionChoices.map(function(v) { return page.resolutionLabel(v, page.selectedScreen) })
                                    current: page.selectedConfig.resolution
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "resolution", value) }
                                }
                                Divider {}
                                ChoiceRow {
                                    label: qsTr("Frame rate")
                                    values: page.fpsChoices
                                    labels: page.fpsChoices.map(function(v) { return page.fpsLabel(v, page.selectedScreen) })
                                    current: String(page.selectedConfig.fps)
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "fps", value) }
                                }
                                Divider {}
                                RowLayout {
                                    Layout.fillWidth: true
                                    Layout.minimumHeight: Style.px(64, Window.window)
                                    spacing: Style.px(16, Window.window)
                                    RowLabel { label: qsTr("Bitrate"); hint: qsTr("Automatic follows resolution and frame rate") }
                                    ConsoleSpinBox {
                                        Layout.preferredWidth: Style.px(340, Window.window)
                                        Layout.minimumWidth: Style.px(340, Window.window)
                                        Layout.maximumWidth: Style.px(340, Window.window)
                                        from: 0
                                        to: 500
                                        stepSize: 5
                                        editable: true
                                        value: page.selectedConfig.bitrateMbps || 0
                                        textFromValue: function(value) { return value === 0 ? qsTr("Automatic") : qsTr("%1 Mbit/s").arg(value) }
                                        valueFromText: function(text) { return parseInt(text) || 0 }
                                        onValueModified: page.setSlotValue(page.selectedSlot, "bitrateMbps", value)
                                    }
                                }
                                Divider {}
                                ChoiceRow {
                                    label: qsTr("Video codec")
                                    values: ["settings", "auto", "H.264", "HEVC", "AV1", "PyroWave"]
                                    labels: values.map(function(v) { return page.valueLabel(v) })
                                    current: page.selectedConfig.codec || "settings"
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "codec", value) }
                                }
                                Divider {}
                                ChoiceRow {
                                    label: qsTr("Video decoder")
                                    values: ["settings", "auto", "hardware", "software"]
                                    labels: values.map(function(v) { return page.valueLabel(v) })
                                    current: page.selectedConfig.decoder || "settings"
                                    onPicked: function(value) { page.setSlotValue(page.selectedSlot, "decoder", value) }
                                }
                                Divider {}
                                SwitchRow { label: qsTr("HDR"); key: "hdr"; owner: page }
                                Divider {}
                                SwitchRow { label: qsTr("YUV 4:4:4"); hint: qsTr("Sharper text, more bandwidth"); key: "yuv444"; owner: page }
                                Divider {}
                                SwitchRow { label: qsTr("V-Sync"); key: "vsync"; owner: page }
                                Divider {}
                                SwitchRow { label: qsTr("Frame pacing"); key: "framePacing"; owner: page }
                                Divider {}
                                SwitchRow { label: qsTr("VRR"); key: "vrr"; owner: page }
                            }

                            // Sound & input
                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: page.tab === "audio"
                                spacing: 0
                                ToggleRow {
                                    label: qsTr("Sound")
                                    hint: qsTr("Switches right away, also while streaming")
                                    values: [false, true]
                                    labels: [qsTr("On"), qsTr("Off")]
                                    current: !!page.selectedConfig.muted
                                    onPicked: function(value) {
                                        page.setSlotValue(page.selectedSlot, "muted", value)
                                        MultiScreen.setMuted(page.selectedSlot, value)
                                    }
                                }
                                ColumnLayout {
                                    Layout.fillWidth: true
                                    enabled: !page.isRunning(page.selectedSlot)
                                    spacing: 0
                                    Divider {}
                                    ChoiceRow {
                                        label: qsTr("Audio channels")
                                        values: ["settings", "stereo", "5.1-surround", "7.1-surround"]
                                        labels: values.map(function(v) { return page.valueLabel(v) })
                                        current: page.selectedConfig.audioConfig || "settings"
                                        onPicked: function(value) { page.setSlotValue(page.selectedSlot, "audioConfig", value) }
                                    }
                                    Divider {}
                                    ChoiceRow {
                                        label: qsTr("System key combos")
                                        hint: qsTr("For example Alt+Tab to the host")
                                        values: ["settings", "never", "fullscreen", "always"]
                                        labels: values.map(function(v) { return page.valueLabel(v) })
                                        current: page.selectedConfig.captureKeys || "settings"
                                        onPicked: function(value) { page.setSlotValue(page.selectedSlot, "captureKeys", value) }
                                    }
                                    Divider {}
                                    SwitchRow { label: qsTr("Multiple controllers"); key: "multiController"; owner: page }
                                    Divider {}
                                    SwitchRow { label: qsTr("Performance overlay"); key: "performanceOverlay"; owner: page }
                                }
                            }

                            // Pairing
                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: page.tab === "pairing"
                                spacing: 0
                                ActionRow {
                                    label: qsTr("Pairing")
                                    hint: MultiScreen.deviceName(page.selectedSlot)
                                    ConsoleText {
                                        anchors.verticalCenter: parent.verticalCenter
                                        role: "secondary"
                                        font.weight: Font.DemiBold
                                        color: page.stateColor(page.selectedSlot)
                                        text: page.stateText(page.selectedSlot)
                                    }
                                    ConsoleButton {
                                        text: qsTr("Check again")
                                        enabled: !page.checking && MultiScreen.pairingSlot < 0
                                        onClicked: page.refresh()
                                    }
                                }
                                Divider {}
                                // Automatic pairing through the pairing service
                                // (tools/pairing-service) next to Vibepollo.
                                ActionRow {
                                    label: qsTr("Pair automatically")
                                    hint: qsTr("Sign in once in the browser; every stream that is not paired yet pairs, gets its permissions and its place next to the others")
                                    ConsoleTextField {
                                        id: serviceField
                                        anchors.verticalCenter: parent.verticalCenter
                                        width: Style.px(260, Window.window)
                                        enabled: !MultiScreen.autoPairing
                                        placeholderText: qsTr("e.g. http://10.8.0.2:47900")
                                        // Defaults to the service on the host itself.
                                        text: MultiScreen.pairServiceUrl(page.hostUuid, page.hostAddress)
                                        onEditingFinished: MultiScreen.setPairServiceUrl(page.hostUuid, text)
                                    }
                                    ConsoleButton {
                                        text: MultiScreen.autoPairing ? qsTr("Cancel") : qsTr("Pair automatically")
                                        enabled: MultiScreen.autoPairing || (serviceField.text.trim().length > 0 && !page.checking
                                                                             && MultiScreen.pairingSlot < 0)
                                        onClicked: {
                                            if (MultiScreen.autoPairing) {
                                                MultiScreen.cancelAutoPair()
                                                return
                                            }
                                            page.errorText = ""
                                            MultiScreen.setPairServiceUrl(page.hostUuid, serviceField.text)
                                            if (!MultiScreen.autoPair(page.hostAddress, page.hostUuid, serviceField.text, page.slots)) {
                                                page.errorText = qsTr("Enter the address of the pairing service, e.g. http://10.8.0.2:47900")
                                            }
                                        }
                                    }
                                }
                                ActionRow {
                                    visible: page.slots.length > 1
                                    label: qsTr("Arrange displays")
                                    hint: qsTr("Places the streams' displays in Vibepollo as your screens sit here (Devices → Arrange client displays). Takes effect when the streams start next.")
                                    ConsoleButton {
                                        text: qsTr("Arrange")
                                        enabled: !MultiScreen.autoPairing && serviceField.text.trim().length > 0 && MultiScreen.pairingSlot < 0
                                        onClicked: {
                                            page.errorText = ""
                                            MultiScreen.setPairServiceUrl(page.hostUuid, serviceField.text)
                                            if (!MultiScreen.arrangeDisplays(page.hostAddress, page.hostUuid, serviceField.text, page.slots)) {
                                                page.errorText = qsTr("Enter the address of the pairing service, e.g. http://10.8.0.2:47900")
                                            }
                                        }
                                    }
                                }
                                ConsoleText {
                                    Layout.fillWidth: true
                                    Layout.bottomMargin: Style.px(12, Window.window)
                                    visible: MultiScreen.autoPairStatus.length > 0
                                    role: "secondary"
                                    wrapMode: Text.Wrap
                                    text: MultiScreen.autoPairStatus
                                }
                                Divider {}
                                ActionRow {
                                    id: manualPairRow
                                    readonly property bool canPair: !page.isRunning(page.selectedSlot) && page.selectedPairState === "unpaired"
                                    readonly property bool canRepair: page.selectedSlot > 0 && !page.isRunning(page.selectedSlot)
                                                                      && ["paired", "unpaired", "error"].indexOf(page.selectedPairState) >= 0
                                    label: page.selectedSlot === 0 ? qsTr("Pair with PIN") : qsTr("Pair again")
                                    hint: page.selectedSlot === 0 ? (canPair ? qsTr("Without the pairing service: shows a PIN to enter in Vibepollo")
                                                                             : qsTr("Stream 1 uses this Moonlight's pairing; change it in the PC list."))
                                          : page.confirmRepair ? qsTr("This stream gets a new client identity and pairs again. Remove the old \"%1\" entry in Vibepollo under Devices afterwards.").arg(MultiScreen.deviceName(page.selectedSlot))
                                          : qsTr("New identity; enter the PIN in Vibepollo")
                                    ConsoleButton {
                                        visible: manualPairRow.canPair || manualPairRow.canRepair
                                        enabled: MultiScreen.pairingSlot < 0 && !MultiScreen.autoPairing
                                        text: manualPairRow.canPair ? qsTr("Pair") : page.confirmRepair ? qsTr("Really pair again?") : qsTr("Pair again")
                                        onClicked: {
                                            page.errorText = ""
                                            if (manualPairRow.canPair && page.selectedSlot === 0) {
                                                page.mainPin = MultiScreen.pairMainWithPin(page.hostUuid)
                                                if (page.mainPin.length === 0) page.errorText = qsTr("Stream 1 cannot pair right now. Try again from the PC list.")
                                            } else if (manualPairRow.canPair) {
                                                MultiScreen.pairSlot(page.hostAddress, page.selectedSlot)
                                            } else if (!page.confirmRepair) {
                                                page.confirmRepair = true
                                            } else {
                                                page.confirmRepair = false
                                                MultiScreen.repairSlot(page.hostAddress, page.selectedSlot)
                                            }
                                        }
                                    }
                                }
                                Divider {}
                                ActionRow {
                                    label: qsTr("All Moonlight settings")
                                    hint: qsTr("Every other setting for this stream")
                                    ConsoleButton {
                                        text: qsTr("Open…")
                                        onClicked: {
                                            if (page.selectedSlot === 0 && typeof window !== "undefined") window.openSettings()
                                            else MultiScreen.openSlotSettings(page.selectedSlot)
                                        }
                                    }
                                }

                                ConsoleText {
                                    Layout.fillWidth: true
                                    Layout.topMargin: Style.px(12, Window.window)
                                    visible: MultiScreen.pairingSlot >= 0 && !MultiScreen.autoPairing
                                    role: "secondary"
                                    wrapMode: Text.Wrap
                                    text: MultiScreen.pairingSlot === 0 && page.mainPin.length > 0
                                          ? qsTr("Enter the PIN %1 for stream 1 in the Vibepollo web interface (PIN page).").arg(page.mainPin)
                                          : qsTr("A Moonlight window shows the PIN for stream %1. Enter it in the Vibepollo web interface.")
                                            .arg(MultiScreen.pairingSlot + 1)
                                }

                                Rectangle {
                                    Layout.fillWidth: true
                                    Layout.topMargin: Style.px(16, Window.window)
                                    implicitHeight: rightsNote.implicitHeight + 2 * Style.px(12, Window.window)
                                    radius: Style.px(8, Window.window)
                                    color: Style.raised
                                    ConsoleText {
                                        id: rightsNote
                                        anchors.fill: parent
                                        anchors.margins: Style.px(12, Window.window)
                                        role: "caption"
                                        wrapMode: Text.Wrap
                                        text: qsTr("Permissions: newly paired devices may only watch in Vibepollo. Under Devices, allow Launch and mouse and keyboard input, or the stream fails with error 409.")
                                    }
                                }
                                Rectangle {
                                    Layout.fillWidth: true
                                    Layout.topMargin: Style.px(10, Window.window)
                                    implicitHeight: scaleNote.implicitHeight + 2 * Style.px(12, Window.window)
                                    radius: Style.px(8, Window.window)
                                    color: Style.raised
                                    ConsoleText {
                                        id: scaleNote
                                        anchors.fill: parent
                                        anchors.margins: Style.px(12, Window.window)
                                        role: "caption"
                                        wrapMode: Text.Wrap
                                        text: qsTr("Scaling: per device in Vibepollo under Devices (dd_virtual_display_scale), or in Windows display settings while it streams. Arrange the displays under Devices → Arrange client displays.")
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
