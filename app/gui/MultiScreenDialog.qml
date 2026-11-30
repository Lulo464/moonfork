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
    property string mainApp: "Desktop"
    property string monitorApp: "Remote Monitor"
    property bool keepMonitors: false
    // Bumped to re-read pairing state after a pairing attempt.
    property int pairRevision: 0
    property string errorText

    readonly property var screens: MultiScreen.screens
    readonly property int unpairedCount: {
        pairRevision
        var count = 0
        for (var i = 0; i < selected.length; i++) {
            if (!MultiScreen.isSlotPaired(hostUuid, i)) count++
        }
        return count
    }

    title: qsTr("Stream on multiple screens")
    width: Math.min(Style.px(900, hostWindow), hostWindow ? hostWindow.width - Style.px(48, hostWindow) : 900)

    function openFor(uuid, name, address) {
        hostUuid = uuid
        hostName = name
        hostAddress = address
        var selection = MultiScreen.loadSelection(uuid)
        selected = selection.screens
        mainApp = selection.mainApp
        monitorApp = selection.monitorApp
        keepMonitors = selection.keepMonitors
        errorText = ""
        pairRevision++
        open()
    }

    function currentSelection() {
        return { "screens": selected, "mainApp": mainApp, "monitorApp": monitorApp, "keepMonitors": keepMonitors }
    }

    function toggleScreen(index) {
        var copy = selected.slice()
        var position = copy.indexOf(index)
        if (position >= 0) copy.splice(position, 1)
        else copy.push(index)
        selected = copy
        MultiScreen.saveSelection(hostUuid, currentSelection())
    }

    function makeMain(index) {
        var copy = selected.slice()
        copy.splice(copy.indexOf(index), 1)
        copy.unshift(index)
        selected = copy
        MultiScreen.saveSelection(hostUuid, currentSelection())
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

    function startStreams() {
        MultiScreen.saveSelection(hostUuid, currentSelection())
        if (MultiScreen.start(hostAddress, currentSelection())) close()
    }

    Connections {
        target: MultiScreen
        function onPairingFinished(slot) { dialog.pairRevision++ }
        function onStartFailed(message) { dialog.errorText = message }
        function onScreensChanged() {
            // Drop screens that went away.
            var copy = []
            for (var i = 0; i < dialog.selected.length; i++) {
                if (dialog.screenAt(dialog.selected[i])) copy.push(dialog.selected[i])
            }
            dialog.selected = copy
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
                Layout.preferredHeight: Style.px(220, dialog.hostWindow)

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
                                text: parent.parent.chosen ? String(parent.parent.order + 1) : "–"
                                color: parent.parent.chosen ? Style.text : Style.disabled
                            }
                            ConsoleText {
                                anchors.horizontalCenter: parent.horizontalCenter
                                role: "caption"
                                text: parent.parent.chosen ? (parent.parent.order === 0 ? dialog.mainApp : qsTr("Remote Monitor"))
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

            ConsoleText {
                Layout.fillWidth: true
                visible: dialog.selected.length === 0
                role: "secondary"
                color: Style.warning
                text: qsTr("Select at least one screen.")
            }

            // One row per selected screen, in stream order.
            Repeater {
                model: dialog.selected
                delegate: Rectangle {
                    readonly property bool paired: { dialog.pairRevision; return MultiScreen.isSlotPaired(dialog.hostUuid, index) }
                    readonly property bool pairing: MultiScreen.pairingSlot === index
                    Layout.fillWidth: true
                    implicitHeight: row.implicitHeight + 2 * Style.px(12, dialog.hostWindow)
                    radius: Style.px(8, dialog.hostWindow)
                    color: Style.surface

                    RowLayout {
                        id: row
                        anchors.fill: parent
                        anchors.margins: Style.px(12, dialog.hostWindow)
                        spacing: Style.px(12, dialog.hostWindow)

                        ConsoleText { role: "heading"; text: String(index + 1) }
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 0
                            ConsoleText {
                                Layout.fillWidth: true
                                elide: Text.ElideRight
                                text: index === 0 ? dialog.mainApp : dialog.monitorApp
                            }
                            ConsoleText {
                                Layout.fillWidth: true
                                elide: Text.ElideRight
                                role: "caption"
                                text: dialog.describe(dialog.screenAt(modelData))
                            }
                        }
                        ConsoleText {
                            role: "secondary"
                            color: parent.parent.paired ? Style.ok : Style.warning
                            text: parent.parent.pairing ? qsTr("Pairing…")
                                  : parent.parent.paired ? qsTr("Paired") : qsTr("Not paired")
                        }
                        ConsoleButton {
                            visible: !parent.parent.paired
                            enabled: MultiScreen.pairingSlot < 0
                            text: qsTr("Pair")
                            onClicked: {
                                dialog.errorText = ""
                                MultiScreen.pairSlot(dialog.hostAddress, index)
                            }
                        }
                        ConsoleButton {
                            visible: index > 0
                            text: qsTr("Make main")
                            onClicked: dialog.makeMain(modelData)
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
                        MultiScreen.saveSelection(dialog.hostUuid, dialog.currentSelection())
                    }
                }
            }

            ConsoleCheckBox {
                Layout.fillWidth: true
                text: qsTr("Keep extra screens running when screen 1 ends")
                checked: dialog.keepMonitors
                onToggled: {
                    dialog.keepMonitors = checked
                    MultiScreen.saveSelection(dialog.hostUuid, dialog.currentSelection())
                }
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
                id: startButton
                primary: true
                enabled: dialog.selected.length > 0 && dialog.unpairedCount === 0 && MultiScreen.pairingSlot < 0
                text: dialog.unpairedCount > 0 ? qsTr("Pair every screen first")
                                               : qsTr("Start %n stream(s)", "", dialog.selected.length)
                onClicked: dialog.startStreams()
            }
        }
    }
}
