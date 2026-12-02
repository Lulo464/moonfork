pragma Singleton
import QtQuick 2.9
QtObject {
    signal updateAvailable(string version, string url)
    signal updatePrompt(string newVersion)
    function start() {}
    function dismissUpdate(version) {}
    function installUpdate() {}
    property bool notifyPrereleases: false
    property bool canInstall: false
    property bool askToUpdate: true
    property string installState: ""
    property string installError: ""
    property string latestVersion: ""
    property string checkState: ""
}
