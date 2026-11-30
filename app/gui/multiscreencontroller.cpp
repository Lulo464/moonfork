#include "multiscreencontroller.h"

#include "cli/multistream.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
#include <QProcess>
#include <QScreen>
#include <QSettings>
#include <QSysInfo>

#define SER_MULTISCREEN "multiscreen"

using CliMultiStream::Launcher;

MultiScreenController::MultiScreenController(QObject* parent)
    : QObject(parent)
{
    auto app = qobject_cast<QGuiApplication*>(QCoreApplication::instance());
    if (app != nullptr) {
        connect(app, &QGuiApplication::screenAdded, this, &MultiScreenController::screensChanged);
        connect(app, &QGuiApplication::screenRemoved, this, &MultiScreenController::screensChanged);
        connect(app, &QGuiApplication::primaryScreenChanged, this, &MultiScreenController::screensChanged);
    }
}

MultiScreenController::~MultiScreenController()
{
    // Closing the main window ends its streams; give them a moment to say
    // goodbye to the host instead of killing them outright.
    for (QProcess* process : std::as_const(m_Streams)) {
        if (process != nullptr) {
            process->disconnect(this);
            process->terminate();
            if (!process->waitForFinished(3000)) {
                process->kill();
            }
        }
    }
}

QVariantList MultiScreenController::screens() const
{
    QVariantList result;
    const QList<QScreen*> screens = QGuiApplication::screens();
    QScreen* primary = QGuiApplication::primaryScreen();
    for (int i = 0; i < screens.size(); i++) {
        QScreen* screen = screens.at(i);
        const QRect geometry = screen->geometry();
        const QSize pixels = geometry.size() * screen->devicePixelRatio();
        QVariantMap entry;
        entry["index"] = i;
        entry["name"] = screen->name();
        entry["model"] = screen->model();
        entry["x"] = geometry.x();
        entry["y"] = geometry.y();
        entry["width"] = geometry.width();
        entry["height"] = geometry.height();
        entry["pixelWidth"] = pixels.width();
        entry["pixelHeight"] = pixels.height();
        entry["refreshRate"] = qRound(screen->refreshRate());
        entry["primary"] = screen == primary;
        result.append(entry);
    }
    return result;
}

QVariantList MultiScreenController::runningSlots() const
{
    QVariantList result;
    for (QProcess* process : m_Streams) {
        result.append(process != nullptr);
    }
    return result;
}

QVariantMap MultiScreenController::defaultSlot(int slot) const
{
    QVariantMap config;
    config["screen"] = -1;
    config["app"] = slot == 0 ? "Desktop" : "Remote Monitor";
    config["resolution"] = "native";
    config["fps"] = "native";
    config["displayMode"] = "borderless";
    config["absoluteMouse"] = true;
    // One stream with sound is enough; the host plays the same audio to all.
    config["muted"] = slot > 0;
    // 0: Moonlight picks the bitrate for the resolution and frame rate.
    config["bitrateMbps"] = 0;
    // "settings" leaves these to the slot's own Moonlight settings.
    for (const char* key : {"codec", "decoder", "audioConfig", "captureKeys", "hdr", "yuv444",
                            "vsync", "framePacing", "vrr", "performanceOverlay", "multiController"}) {
        config[key] = "settings";
    }
    return config;
}

QVariantList MultiScreenController::loadSlots(const QString& hostUuid) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);

    QVariantList slotList;
    const int count = settings.beginReadArray("slotList");
    for (int i = 0; i < count; i++) {
        settings.setArrayIndex(i);
        QVariantMap config = defaultSlot(i);
        for (const QString& key : settings.childKeys()) {
            config[key] = settings.value(key);
        }
        // QSettings returns strings for booleans and numbers from INI files.
        config["screen"] = config["screen"].toInt();
        config["absoluteMouse"] = QVariant(config["absoluteMouse"]).toBool();
        config["muted"] = QVariant(config["muted"]).toBool();
        config["bitrateMbps"] = config["bitrateMbps"].toInt();
        slotList.append(config);
    }
    settings.endArray();

    if (slotList.isEmpty()) {
        // Earlier versions stored a plain screen order; start from that, or
        // from every screen with the primary one first.
        QList<int> order;
        for (const QString& value : settings.value("screens").toStringList()) {
            order.append(value.toInt());
        }
        if (order.isEmpty()) {
            const QList<QScreen*> all = QGuiApplication::screens();
            const int primary = all.indexOf(QGuiApplication::primaryScreen());
            if (primary >= 0) order.append(primary);
            for (int i = 0; i < all.size(); i++) {
                if (i != primary) order.append(i);
            }
        }
        for (int i = 0; i < order.size(); i++) {
            QVariantMap config = defaultSlot(i);
            config["screen"] = order.at(i);
            slotList.append(config);
        }
    }
    return slotList;
}

void MultiScreenController::saveSlots(const QString& hostUuid, const QVariantList& slotList)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);
    settings.remove("slotList");
    settings.beginWriteArray("slotList", slotList.size());
    for (int i = 0; i < slotList.size(); i++) {
        settings.setArrayIndex(i);
        const QVariantMap config = slotList.at(i).toMap();
        for (auto it = config.cbegin(); it != config.cend(); ++it) {
            settings.setValue(it.key(), it.value());
        }
    }
    settings.endArray();
}

QString MultiScreenController::slotDir(int slot) const
{
    return Launcher::profileDir(Launcher::defaultProfileRoot(), slot);
}

QStringList MultiScreenController::identityArgs(int slot) const
{
    if (slot == 0) {
        // Stream 1 uses this Moonlight's own pairing, so two screens need one
        // extra pairing, not two. Vibepollo lets a client hold a normal stream
        // and a Remote Monitor at once. Follow this process's settings location.
        const QString ownDir = QCoreApplication::instance()->property("moonlightConfigDir").toString();
        return ownDir.isEmpty() ? QStringList() : QStringList {"--config-dir", ownDir};
    }
    return {"--config-dir", slotDir(slot)};
}

QString MultiScreenController::settingsFile(int slot) const
{
    // A slot's Moonlight runs with --config-dir, which stores its settings
    // as <dir>/<organization>/<application>.ini.
    return QDir(slotDir(slot)).filePath(QCoreApplication::organizationName() + "/" +
                                        QCoreApplication::applicationName() + ".ini");
}

QString MultiScreenController::controlDir(int slot) const
{
    return slot == 0 ? QDir(Launcher::defaultProfileRoot()).filePath("main") : slotDir(slot);
}

QString MultiScreenController::controlFile(int slot) const
{
    return QDir(controlDir(slot)).filePath("stream-control.ini");
}

QString MultiScreenController::deviceName(int slot) const
{
    if (slot == 0) {
        return tr("This Moonlight's pairing");
    }
    return tr("%1 screen %2").arg(QSysInfo::machineHostName()).arg(slot + 1);
}

void MultiScreenController::setSlotState(int slot, const QString& state)
{
    while (m_SlotStates.size() <= slot) {
        m_SlotStates.append(QString());
    }
    if (m_SlotStates.at(slot).toString() != state) {
        m_SlotStates[slot] = state;
        emit slotStatesChanged();
    }
}

void MultiScreenController::checkSlots(const QString& hostAddress, int slotCount)
{
    // Drop an older check that is still running.
    m_CheckGeneration++;
    for (QProcess* process : std::as_const(m_CheckProcesses)) {
        process->disconnect(this);
        process->kill();
        process->deleteLater();
    }
    m_CheckProcesses.clear();

    QVariantList previous = m_SlotStates;
    m_SlotStates.clear();
    for (int slot = 0; slot < slotCount; slot++) {
        if (m_Streams.value(slot) != nullptr) {
            // A running stream proves the pairing; its identity is busy.
            m_SlotStates.append("paired");
        }
        else {
            // No settings yet means no client identity: nothing to ask.
            m_SlotStates.append(slot == 0 || QFile::exists(settingsFile(slot)) ? "checking" : "unpaired");
        }
    }
    emit slotStatesChanged();

    if (hostAddress.isEmpty()) {
        return;
    }

    const int generation = m_CheckGeneration;
    for (int slot = 0; slot < slotCount; slot++) {
        if (m_SlotStates.at(slot).toString() != "checking" || slot == m_PairingSlot) {
            continue;
        }

        // `list` asks the host with this slot's identity, which is exactly
        // what a stream does. Its exit code says paired (0), not paired (2)
        // or unreachable (3).
        auto process = new QProcess(this);
        m_CheckProcesses.append(process);
        connect(process, &QProcess::finished, this, [this, process, slot, generation](int exitCode, QProcess::ExitStatus status) {
            m_CheckProcesses.removeAll(process);
            process->deleteLater();
            if (generation != m_CheckGeneration) {
                return;
            }
            if (status != QProcess::NormalExit) setSlotState(slot, "error");
            else if (exitCode == 0) setSlotState(slot, "paired");
            else if (exitCode == 2) setSlotState(slot, "unpaired");
            else if (exitCode == 3) setSlotState(slot, "offline");
            else setSlotState(slot, "error");
        });
        connect(process, &QProcess::errorOccurred, this, [this, process, slot, generation](QProcess::ProcessError error) {
            if (error != QProcess::FailedToStart) {
                return;
            }
            m_CheckProcesses.removeAll(process);
            process->deleteLater();
            if (generation == m_CheckGeneration) {
                setSlotState(slot, "error");
            }
        });
        process->start(QCoreApplication::applicationFilePath(),
                       identityArgs(slot) + QStringList {"list", hostAddress});
    }
}

bool MultiScreenController::pairSlot(const QString& hostAddress, int slot)
{
    if (m_PairProcess != nullptr || hostAddress.isEmpty() || slot < 0 || m_Streams.value(slot) != nullptr) {
        return false;
    }

    // Name this identity for the host's device list before it pairs. Stream 1
    // is this Moonlight's own pairing and keeps its name.
    if (slot > 0) {
        QSettings identity(settingsFile(slot), QSettings::IniFormat);
        identity.setValue("multiscreen/deviceName", deviceName(slot));
    }

    m_PairProcess = new QProcess(this);
    m_PairingSlot = slot;
    emit pairingSlotChanged();
    setSlotState(slot, "pairing");

    auto finish = [this] {
        if (m_PairProcess == nullptr) {
            return;
        }
        const int slot = m_PairingSlot;
        m_PairProcess->deleteLater();
        m_PairProcess = nullptr;
        m_PairingSlot = -1;
        emit pairingSlotChanged();
        emit pairingFinished(slot);
    };
    connect(m_PairProcess, &QProcess::finished, this, finish);
    connect(m_PairProcess, &QProcess::errorOccurred, this, [finish](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart) {
            finish();
        }
    });

    m_PairProcess->start(QCoreApplication::applicationFilePath(),
                         identityArgs(slot) + QStringList {"pair", hostAddress});
    return true;
}

bool MultiScreenController::repairSlot(const QString& hostAddress, int slot)
{
    // Stream 1 is this Moonlight's own pairing: never throw it away here.
    if (m_PairProcess != nullptr || hostAddress.isEmpty() || slot < 1 || m_Streams.value(slot) != nullptr) {
        return false;
    }
    // A new directory means a new certificate, so the host sees a new client.
    QDir(slotDir(slot)).removeRecursively();
    return pairSlot(hostAddress, slot);
}

void MultiScreenController::setMuted(int slot, bool muted)
{
    QDir().mkpath(controlDir(slot));
    QSettings control(controlFile(slot), QSettings::IniFormat);
    control.setValue("muted", muted);
}

bool MultiScreenController::startStream(const QString& hostAddress, int slot, const QVariantMap& config)
{
    if (hostAddress.isEmpty() || slot < 0 || m_Streams.value(slot) != nullptr || slot == m_PairingSlot) {
        return false;
    }

    const QString app = config.value("app").toString().trimmed();
    if (app.isEmpty()) {
        emit streamFailed(slot, tr("Enter the app to stream."));
        return false;
    }

    QStringList args = identityArgs(slot) + QStringList {
        "stream", hostAddress, app,
        "--control-file", controlFile(slot),
    };

    const int screenIndex = config.value("screen", -1).toInt();
    QScreen* screen = QGuiApplication::screens().value(screenIndex);
    if (screen != nullptr) {
        args << "--screen" << QString::number(screenIndex);
    }

    const QString resolution = config.value("resolution", "native").toString();
    if (resolution == "native" && screen != nullptr) {
        const QSize pixels = screen->geometry().size() * screen->devicePixelRatio();
        args << "--resolution" << QString("%1x%2").arg(pixels.width() & ~1).arg(pixels.height() & ~1);
    }
    else if (resolution.contains('x')) {
        args << "--resolution" << resolution;
    }

    const QString fps = config.value("fps", "native").toString();
    if (fps == "native" && screen != nullptr && qRound(screen->refreshRate()) > 0) {
        args << "--fps" << QString::number(qRound(screen->refreshRate()));
    }
    else if (fps != "native" && fps != "settings") {
        args << "--fps" << fps;
    }

    const QString displayMode = config.value("displayMode", "borderless").toString();
    if (displayMode != "settings") {
        args << "--display-mode" << displayMode;
    }
    args << (config.value("absoluteMouse", true).toBool() ? "--absolute-mouse" : "--no-absolute-mouse");

    // Bitrate: with a resolution or frame rate given, Moonlight otherwise
    // picks its default for them.
    const int bitrateMbps = config.value("bitrateMbps", 0).toInt();
    if (bitrateMbps > 0) {
        args << "--bitrate" << QString::number(bitrateMbps * 1000);
    }

    // Choices passed through unless left to the slot's settings.
    const QList<QPair<QString, QString>> choices {
        {"codec", "--video-codec"},
        {"decoder", "--video-decoder"},
        {"audioConfig", "--audio-config"},
        {"captureKeys", "--capture-system-keys"},
    };
    for (const auto& choice : choices) {
        const QString value = config.value(choice.first, "settings").toString();
        if (value != "settings" && !value.isEmpty()) {
            args << choice.second << value;
        }
    }

    // On/off switches: "on" -> --name, "off" -> --no-name.
    const QList<QPair<QString, QString>> toggles {
        {"hdr", "hdr"},
        {"yuv444", "yuv444"},
        {"vsync", "vsync"},
        {"framePacing", "frame-pacing"},
        {"vrr", "vrr"},
        {"performanceOverlay", "performance-overlay"},
        {"multiController", "multi-controller"},
    };
    for (const auto& toggle : toggles) {
        const QString value = config.value(toggle.first, "settings").toString();
        if (value == "on") args << "--" + toggle.second;
        else if (value == "off") args << "--no-" + toggle.second;
    }

    // The stream reads its mute state from here, now and while it runs.
    setMuted(slot, config.value("muted").toBool());

    while (m_Streams.size() <= slot) {
        m_Streams.append(nullptr);
    }
    auto process = new QProcess(this);
    m_Streams[slot] = process;
    connect(process, &QProcess::finished, this, [this, process, slot](int exitCode, QProcess::ExitStatus status) {
        if (m_Streams.value(slot) == process) {
            m_Streams[slot] = nullptr;
            emit runningSlotsChanged();
        }
        process->deleteLater();
        emit streamFinished(slot, status == QProcess::NormalExit ? exitCode : -1);
    });
    connect(process, &QProcess::errorOccurred, this, [this, process, slot](QProcess::ProcessError error) {
        if (error != QProcess::FailedToStart) {
            return;
        }
        if (m_Streams.value(slot) == process) {
            m_Streams[slot] = nullptr;
            emit runningSlotsChanged();
        }
        process->deleteLater();
        emit streamFailed(slot, tr("Moonlight could not start the stream."));
    });
    process->start(QCoreApplication::applicationFilePath(), args);
    emit runningSlotsChanged();
    return true;
}

void MultiScreenController::stopStream(int slot)
{
    QProcess* process = m_Streams.value(slot);
    if (process != nullptr) {
        // Like closing the stream window: the stream ends, the host keeps
        // or releases the display according to its own settings.
        process->terminate();
    }
}

void MultiScreenController::stopAll()
{
    for (int slot = 0; slot < m_Streams.size(); slot++) {
        stopStream(slot);
    }
}

bool MultiScreenController::openSlotSettings(int slot)
{
    // Stream 1 uses this Moonlight's settings; the panel opens its Settings page.
    if (slot < 1) {
        return false;
    }
    QDir().mkpath(slotDir(slot));
    return QProcess::startDetached(QCoreApplication::applicationFilePath(), {"--config-dir", slotDir(slot)});
}
