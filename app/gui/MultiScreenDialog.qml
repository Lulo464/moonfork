import QtQuick 2.9
import QtQuick.Controls 2.5
import QtQuick.Layouts 1.3
import QtQuick.Window 2.2

import MultiScreen 1.0
import "ConsoleStyle.js" as Style

// Streams one Vibepollo host across several screens of this computer. The
// first selected screen shows the main app, every further one a Remote
// Monitor (an extra virtual display on the host). Each screen streams with
// its own paired client identity, so each needs pairing once.
NavigableDialog {
    id: dialog

    property string hostUuid
    property string hostName
    property string hostAddress

    // Selected screen indexes in stream order; the first is the main screen.
    property var selected: []
    // Per slot: "native" or "<w>x<h>" / a frame rate.
    property var resolutions: []
    property var fps: []
    property string mainApp: "Desktop"
    property string monitorApp: "Remote Monitor"
    property bool keepMonitors: false
    property int startDelay: 8
    property string errorText

    readonly property var screens: MultiScreen.screens
    readonly property var slotStates: MultiScreen.slotStates
    readonly property bool checking: slotStates.indexOf("checking") >= 0
    readonly property int readyCount: {
        var count = 0
        for (var i = 0; i < selected.length; i++) {
            if (slotStates[i] === "paired") count++
        }
        return count
    }

    readonly property var resolutionChoices: ["native", "1280x720", "1920x1080", "2560x1440", "3440x1440", "3840x2160"]
    readonly property var fpsChoices: ["native", "30", "60", "90", "120", "144", "165", "240"]

    title: qsTr("Stream on multiple screens")
    width: Math.min(Style.px(980, hostWindow), hostWindow ? hostWindow.width - Style.px(48, hostWindow) : 980)

    function openFor(uuid, name, address) {
        hostUuid = uuid
        hostName = name
        hostAddress = address
        var selection = MultiScreen.loadSelection(uuid)
        selected = selection.screens
        resolutions = selection.resolutions
        fps = selection.fps
        mainApp = selection.mainApp
        monitorApp = selection.monitorApp
        keepMonitors = selection.keepMonitors
        startDelay = selection.startDelay
        errorText = ""
        open()
        refresh()
    }

    function refresh() {
        MultiScreen.checkSlots(hostAddress, selected.length)
    }

    function currentSelection() {
        return { "screens": selected, "resolutions": resolutions, "fps": fps,
                 "mainApp": mainApp, "monitorApp": monitorApp, "keepMonitors": keepMonitors,
                 "startDelay": startDelay }
    }

    function save() {
        MultiScreen.saveSelection(hostUuid, currentSelection())
    }

    function toggleScreen(index) {
        var copy = selected.slice(), res = resolutions.slice(), rates = fps.slice()
        var position = copy.indexOf(index)
        if (position >= 0) {
            copy.splice(position, 1); res.splice(position, 1); rates.splice(position, 1)
        } else {
            copy.push(index); res.push("native"); rates.push("native")
        }
        selected = copy; resolutions = res; fps = rates
        save()
        refresh()
    }

    function makeMain(index) {
        var position = selected.indexOf(index)
        var copy = selected.slice(), res = resolutions.slice(), rates = fps.slice()
        copy.unshift(copy.splice(position, 1)[0])
        res.unshift(res.splice(position, 1)[0])
        rates.unshift(rates.splice(position, 1)[0])
        selected = copy; resolutions = res; fps = rates
        save()
    }

    function setSlotValue(listName, slot, value) {
        var copy = dialog[listName].slice()
        copy[slot] = value
        dialog[listName] = copy
        save()
    }

    function screenAt(index) {
        for (var i = 0; i < screens.length; i++) {
            if (screens[i].index === index) return screens[i]
        }
        return null
    }

    function describe(screen) {
        if (!screen) return qsTr("Disconnected screen")
        var label = screen.model && screen.model.length ? screen.model : screen.name
        return qsTr("%1 · %2×%3 · %4 Hz").arg(label).arg(screen.pixelWidth).arg(screen.pixelHeight).arg(screen.refreshRate)
    }

    function resolutionLabel(value, screen) {
        if (value === "native") {
            return screen ? qsTr("Like this screen (%1×%2)").arg(screen.pixelWidth).arg(screen.pixelHeight) : qsTr("Like this screen")
        }
        return value.replace("x", "×")
    }

    function fpsLabel(value, screen) {
        if (value === "native") {
            return screen ? qsTr("Like this screen (%1 Hz)").arg(screen.refreshRate) : qsTr("Like this screen")
        }
        return qsTr("%1 FPS").arg(value)
    }

    function stateText(state) {
        switch (state) {
        case "checking": return qsTr("Checking…")
        case "pairing": return qsTr("Pairing…")
        case "paired": return qsTr("Paired")
        case "unpaired": return qsTr("Not paired")
        case "offline": return qsTr("Host not reachable")
        case "error": return qsTr("Check failed")
        default: return ""
        }
    }

    function stateColor(state) {
        return state === "paired" ? Style.ok : state === "checking" || state === "pairing" ? Style.muted
             : state === "offline" || state === "error" ? Style.error : Style.warning
    }

    function startStreams() {
        save()
        if (MultiScreen.start(hostAddress, currentSelection())) close()
    }

    Connections {
        target: MultiScreen
        function onPairingFinished(slot) { dialog.refresh() }
        function onStartFailed(message) { dialog.errorText = message }
        function onScreensChanged() {
            // Drop screens that went away.
            var copy = [], res = [], rates = []
            for (var i = 0; i < dialog.selected.length; i++) {
                if (dialog.screenAt(dialog.selected[i])) {
                    copy.push(dialog.selected[i]); res.push(dialog.resolutions[i]); rates.push(dialog.fps[i])
                }
            }
            dialog.selected = copy; dialog.resolutions = res; dialog.fps = rates
        }
    }

    contentItem: Flickable {
        implicitHeight: Math.min(column.implicitHeight, dialog.hostWindow ? dialog.hostWindow.height * 0.7 : column.implicitHeight)
        contentHeight: column.implicitHeight
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        ScrollBar.vertical: ScrollBar { }

        ColumnLayout {
            id: column
            width: parent.width
            spacing: Style.px(16, dialog.hostWindow)

            ConsoleText {
                Layout.fillWidth: true
                role: "secondary"
                wrapMode: Text.Wrap
                text: qsTr("Choose the screens for %1 in the order you want them. The first screen shows %2, every further screen becomes an extra display on the host.")
                      .arg(dialog.hostName).arg(dialog.mainApp)
            }

            // Screen layout, drawn to scale. Click a screen to add or remove it.
            Item {
                id: layoutArea
                Layout.fillWidth: true
                Layout.preferredHeight: Style.px(200, dialog.hostWindow)

                readonly property var bounds: {
                    var minX = 0, minY = 0, maxX = 1, maxY = 1
                    for (var i = 0; i < dialog.screens.length; i++) {
                        var s = dialog.screens[i]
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
                    model: dialog.screens
                    delegate: Rectangle {
                        id: screenRect
                        readonly property int order: dialog.selected.indexOf(modelData.index)
                        readonly property bool chosen: order >= 0
                        readonly property real gap: Style.px(3, dialog.hostWindow)
                        x: layoutArea.offsetX + (modelData.x - layoutArea.bounds.x) * layoutArea.factor + gap
                        y: layoutArea.offsetY + (modelData.y - layoutArea.bounds.y) * layoutArea.factor + gap
                        width: modelData.width * layoutArea.factor - 2 * gap
                        height: modelData.height * layoutArea.factor - 2 * gap
                        radius: Style.px(6, dialog.hostWindow)
                        color: chosen ? (order === 0 ? "#2D4A3B" : "#24364A") : Style.surface
                        border.width: screenButton.hovered || screenButton.activeFocus ? 2 : 1
                        border.color: chosen ? (order === 0 ? Style.ok : "#6FA8DC") : Style.outline

                        Column {
                            anchors.centerIn: parent
                            spacing: Style.px(2, dialog.hostWindow)
                            ConsoleText {
                                anchors.horizontalCenter: parent.horizontalCenter
                                role: "title"
                                text: screenRect.chosen ? String(screenRect.order + 1) : "–"
                                color: screenRect.chosen ? Style.text : Style.disabled
                            }
                            ConsoleText {
                                anchors.horizontalCenter: parent.horizontalCenter
                                role: "caption"
                                text: screenRect.chosen ? (screenRect.order === 0 ? dialog.mainApp : qsTr("Remote Monitor"))
                                                        : qsTr("Screen %1").arg(modelData.index)
                            }
                        }

                        // Invisible button: mouse, keyboard and gamepad toggle the screen.
                        Button {
                            id: screenButton
                            anchors.fill: parent
                            opacity: 0
                            hoverEnabled: true
                            Accessible.name: qsTr("Screen %1").arg(modelData.index)
                            onClicked: dialog.toggleScreen(modelData.index)
                        }
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                ConsoleText {
                    Layout.fillWidth: true
                    role: "secondary"
                    color: dialog.selected.length === 0 ? Style.warning : Style.muted
                    text: dialog.selected.length === 0 ? qsTr("Select at least one screen.")
                          : qsTr("%1 of %2 screens paired with the host").arg(dialog.readyCount).arg(dialog.selected.length)
                }
                ConsoleButton {
                    text: qsTr("Check again")
                    enabled: !dialog.checking && MultiScreen.pairingSlot < 0
                    onClicked: dialog.refresh()
                }
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "caption"
                color: Style.warning
                wrapMode: Text.Wrap
                visible: dialog.selected.length > 1
                text: qsTr("Vibepollo lets newly paired devices only watch. After pairing, open Devices in the Vibepollo web interface and give every \"%1\" device the Launch permission and mouse and keyboard input, or the extra screens fail with error 409.")
                      .arg(MultiScreen.deviceName(1).replace(/\d+$/, "…"))
            }

            // One card per selected screen, in stream order.
            Repeater {
                model: dialog.selected
                delegate: Rectangle {
                    id: slotCard
                    readonly property int slot: index
                    readonly property var screen: dialog.screenAt(modelData)
                    readonly property string slotState: dialog.slotStates[index] || ""
                    property bool confirmRepair: false
                    Layout.fillWidth: true
                    implicitHeight: slotColumn.implicitHeight + 2 * Style.px(12, dialog.hostWindow)
                    radius: Style.px(8, dialog.hostWindow)
                    color: Style.surface

                    Timer { id: confirmTimer; interval: 4000; onTriggered: slotCard.confirmRepair = false }

                    ColumnLayout {
                        id: slotColumn
                        anchors.fill: parent
                        anchors.margins: Style.px(12, dialog.hostWindow)
                        spacing: Style.px(8, dialog.hostWindow)

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Style.px(12, dialog.hostWindow)

                            ConsoleText { role: "heading"; text: String(slotCard.slot + 1) }
                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 0
                                ConsoleText {
                                    Layout.fillWidth: true
                                    elide: Text.ElideRight
                                    text: slotCard.slot === 0 ? dialog.mainApp : dialog.monitorApp
                                }
                                ConsoleText {
                                    Layout.fillWidth: true
                                    elide: Text.ElideRight
                                    role: "caption"
                                    text: dialog.describe(slotCard.screen) + " · " + MultiScreen.deviceName(slotCard.slot)
                                }
                            }
                            ConsoleText {
                                role: "secondary"
                                color: dialog.stateColor(slotCard.slotState)
                                text: dialog.stateText(slotCard.slotState)
                            }
                            ConsoleButton {
                                // Unpaired: pair. Otherwise: throw the identity away and
                                // pair a fresh one (asks for a second click first).
                                visible: ["paired", "unpaired", "error"].indexOf(slotCard.slotState) >= 0
                                enabled: MultiScreen.pairingSlot < 0
                                text: slotCard.slotState === "unpaired" ? qsTr("Pair")
                                      : slotCard.confirmRepair ? qsTr("Really pair again?") : qsTr("Pair again")
                                onClicked: {
                                    dialog.errorText = ""
                                    if (slotCard.slotState === "unpaired") {
                                        MultiScreen.pairSlot(dialog.hostAddress, slotCard.slot)
                                    } else if (!slotCard.confirmRepair) {
                                        slotCard.confirmRepair = true
                                        confirmTimer.restart()
                                    } else {
                                        slotCard.confirmRepair = false
                                        MultiScreen.repairSlot(dialog.hostAddress, slotCard.slot)
                                    }
                                }
                            }
                            ConsoleButton {
                                visible: slotCard.slot > 0
                                text: qsTr("Make main")
                                onClicked: dialog.makeMain(modelData)
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Style.px(12, dialog.hostWindow)
                            ConsoleText { role: "secondary"; text: qsTr("Resolution") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                // Plain labels: the shared delegate reads modelData without a textRole.
                                model: dialog.resolutionChoices.map(function(value) { return dialog.resolutionLabel(value, slotCard.screen) })
                                currentIndex: Math.max(0, dialog.resolutionChoices.indexOf(dialog.resolutions[slotCard.slot] || "native"))
                                onActivated: function(i) { dialog.setSlotValue("resolutions", slotCard.slot, dialog.resolutionChoices[i]) }
                            }
                            ConsoleText { role: "secondary"; text: qsTr("Frame rate") }
                            AutoResizingComboBox {
                                Layout.fillWidth: true
                                Layout.preferredWidth: 1
                                // Plain labels: the shared delegate reads modelData without a textRole.
                                model: dialog.fpsChoices.map(function(value) { return dialog.fpsLabel(value, slotCard.screen) })
                                currentIndex: Math.max(0, dialog.fpsChoices.indexOf(dialog.fps[slotCard.slot] || "native"))
                                onActivated: function(i) { dialog.setSlotValue("fps", slotCard.slot, dialog.fpsChoices[i]) }
                            }
                        }

                        ConsoleText {
                            Layout.fillWidth: true
                            visible: slotCard.confirmRepair
                            role: "caption"
                            color: Style.warning
                            wrapMode: Text.Wrap
                            text: qsTr("This screen gets a new client identity and pairs again. Remove the old \"%1\" entry in Vibepollo under Devices afterwards.")
                                  .arg(MultiScreen.deviceName(slotCard.slot))
                        }
                    }
                }
            }

            ConsoleText {
                Layout.fillWidth: true
                visible: MultiScreen.pairingSlot >= 0
                role: "secondary"
                wrapMode: Text.Wrap
                text: qsTr("A Moonlight window shows the PIN for screen %1. Enter it in the Vibepollo web interface.")
                      .arg(MultiScreen.pairingSlot + 1)
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Style.px(12, dialog.hostWindow)
                ConsoleText { text: qsTr("App on screen 1") }
                ConsoleTextField {
                    Layout.fillWidth: true
                    text: dialog.mainApp
                    placeholderText: "Desktop"
                    onEditingFinished: {
                        dialog.mainApp = text.length ? text : "Desktop"
                        dialog.save()
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Style.px(12, dialog.hostWindow)
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 0
                    ConsoleText { text: qsTr("Wait before each further screen") }
                    ConsoleText {
                        Layout.fillWidth: true
                        role: "caption"
                        wrapMode: Text.Wrap
                        text: qsTr("Vibepollo starts one stream at a time. Raise this if a screen reports \"Another stream operation is still running\". Moonlight also retries on its own for up to 45 seconds.")
                    }
                }
                ConsoleSpinBox {
                    from: 0
                    to: 120
                    editable: true
                    value: dialog.startDelay
                    textFromValue: function(value) { return qsTr("%1 s").arg(value) }
                    valueFromText: function(text) { return parseInt(text) || 0 }
                    onValueModified: {
                        dialog.startDelay = value
                        dialog.save()
                    }
                }
            }

            ConsoleCheckBox {
                Layout.fillWidth: true
                text: qsTr("Keep extra screens running when screen 1 ends")
                checked: dialog.keepMonitors
                onToggled: {
                    dialog.keepMonitors = checked
                    dialog.save()
                }
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "caption"
                wrapMode: Text.Wrap
                text: qsTr("Scaling: each screen is its own device in Vibepollo (named as shown above). Set its scale under Devices with the dd_virtual_display_scale override, or in Windows display settings while it streams; Vibepollo keeps the choice.")
            }

            ConsoleText {
                Layout.fillWidth: true
                role: "caption"
                wrapMode: Text.Wrap
                text: qsTr("Tip: turn on remote_monitor_mute_audio on the host so only screen 1 plays sound, and arrange the displays under Devices → Arrange client displays. The mouse moves freely between screens; games that capture the mouse only work on one screen.")
            }
        }
    }

    // Always visible, whatever the scroll position of the content.
    footer: ColumnLayout {
        spacing: Style.px(12, dialog.hostWindow)
        ConsoleText {
            Layout.fillWidth: true
            Layout.leftMargin: Style.px(32, dialog.hostWindow)
            Layout.rightMargin: Style.px(32, dialog.hostWindow)
            visible: dialog.errorText.length > 0
            role: "secondary"
            color: Style.error
            wrapMode: Text.Wrap
            text: dialog.errorText
        }
        RowLayout {
            Layout.alignment: Qt.AlignRight
            Layout.rightMargin: Style.px(32, dialog.hostWindow)
            Layout.bottomMargin: Style.px(32, dialog.hostWindow)
            spacing: Style.px(12, dialog.hostWindow)
            ConsoleButton {
                text: qsTr("Close")
                onClicked: dialog.close()
            }
            ConsoleButton {
                primary: true
                enabled: dialog.selected.length > 0 && dialog.readyCount === dialog.selected.length && MultiScreen.pairingSlot < 0
                text: dialog.checking ? qsTr("Checking…")
                      : dialog.readyCount < dialog.selected.length ? qsTr("Pair every screen first")
                      : qsTr("Start %n stream(s)", "", dialog.selected.length)
                onClicked: dialog.startStreams()
            }
        }
    }
}
