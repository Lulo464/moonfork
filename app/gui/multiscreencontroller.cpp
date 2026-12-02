#include "multiscreencontroller.h"

#include "cli/multistream.h"
#include "backend/computermanager.h"

#include <QCoreApplication>
#include <QDateTime>
#include <QDesktopServices>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
#include <QHash>
#include <QJsonDocument>
#include <QJsonObject>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QProcess>
#include <QProcessEnvironment>
#include <QRandomGenerator>
#include <QScreen>
#include <QSettings>
#include <QSysInfo>
#include <QTcpServer>
#include <QTcpSocket>
#include <QTimer>
#include <QCursor>
#include <QUrlQuery>

#include <limits>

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
    cancelAutoPair();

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

NvComputer* MultiScreenController::findComputer(const QString& hostUuid) const
{
    if (m_ComputerManager == nullptr) {
        return nullptr;
    }
    for (NvComputer* computer : m_ComputerManager->getComputers()) {
        QReadLocker lock(&computer->lock);
        if (computer->uuid == hostUuid) {
            return computer;
        }
    }
    return nullptr;
}

bool MultiScreenController::pairMain(const QString& hostUuid, const QString& pin, const QString& otpPassphrase,
                                     const std::function<void(const QString&)>& done)
{
    NvComputer* computer = findComputer(hostUuid);
    if (computer == nullptr || m_PairProcess != nullptr || m_PairingSlot >= 0) {
        return false;
    }
    m_PairingSlot = 0;
    emit pairingSlotChanged();
    setSlotState(0, "pairing");
    // The PC list's own pairing: it stores the host's certificate, so
    // stream 1 and the PC list agree that the host is paired.
    m_MainPairing = connect(m_ComputerManager, &ComputerManager::pairingCompleted, this,
                            [this, computer, done](NvComputer* paired, QString error) {
        if (paired != computer) {
            return;
        }
        disconnect(m_MainPairing);
        m_PairingSlot = -1;
        emit pairingSlotChanged();
        setSlotState(0, error.isEmpty() ? "paired" : "unpaired");
        done(error);
    });
    m_ComputerManager->pairHost(computer, pin, otpPassphrase);
    return true;
}

QString MultiScreenController::pairMainWithPin(const QString& hostUuid)
{
    if (m_ComputerManager == nullptr) {
        return QString();
    }
    const QString pin = m_ComputerManager->generatePinString();
    const bool started = pairMain(hostUuid, pin, QString(), [this](const QString& error) {
        if (!error.isEmpty()) {
            emit streamFailed(0, error);
        }
        emit pairingFinished(0);
    });
    return started ? pin : QString();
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
    else {
        // The saved screen is gone (another monitor setup): the window opens
        // on the primary screen, so ask for its mode. Without this the stream
        // falls back to the slot's saved settings, 60 FPS by default.
        screen = QGuiApplication::primaryScreen();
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
    m_StreamScreens[slot] = config.value("screen", -1).toInt();
    m_StreamStarted[slot] = QDateTime::currentMSecsSinceEpoch();
    if (m_RequestTimer == nullptr) {
        m_RequestTimer = new QTimer(this);
        m_RequestTimer->setInterval(400);
        connect(m_RequestTimer, &QTimer::timeout, this, &MultiScreenController::pollRequests);
    }
    m_RequestTimer->start();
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

QVariantMap MultiScreenController::liveStats(int slot) const
{
    QVariantMap result;
    if (m_Streams.value(slot) == nullptr || !QFile::exists(statusFile(slot))) {
        return result;
    }
    QSettings status(statusFile(slot), QSettings::IniFormat);
    status.beginGroup("live");
    if (QDateTime::currentMSecsSinceEpoch() - status.value("time").toLongLong() > 5000) {
        return result;
    }
    for (const char* key : {"fps", "receivedFps", "targetFps", "mbps", "rttMs", "decodeMs", "droppedPercent"}) {
        result.insert(QString::fromLatin1(key), status.value(key).toDouble());
    }
    return result;
}

QString MultiScreenController::statusFile(int slot) const
{
    return QDir(controlDir(slot)).filePath("stream-status.ini");
}

bool MultiScreenController::startAll(const QString& hostAddress, const QVariantList& slotList)
{
    if (m_StartAll.active || hostAddress.isEmpty() || slotList.isEmpty()) {
        return false;
    }
    m_StartAll = StartAll();
    m_StartAll.active = true;
    m_StartAll.hostAddress = hostAddress;
    m_StartAll.slotList = slotList;
    for (int slot = 0; slot < slotList.size(); slot++) {
        if (m_Streams.value(slot) == nullptr) {
            m_StartAll.queue.append(slot);
        }
    }
    if (m_StartAllTimer == nullptr) {
        m_StartAllTimer = new QTimer(this);
        m_StartAllTimer->setInterval(500);
        connect(m_StartAllTimer, &QTimer::timeout, this, &MultiScreenController::pollStartAll);
    }
    emit startAllChanged();
    startAllNext();
    return true;
}

void MultiScreenController::startAllNext()
{
    if (!m_StartAll.active) {
        return;
    }
    if (m_StartAll.queue.isEmpty()) {
        finishStartAll(m_StartAll.started > 0 ? tr("All streams run.") : tr("All streams were running already."));
        return;
    }
    const int slot = m_StartAll.queue.takeFirst();
    m_StartAll.current = slot;
    // A stale "streaming" from the last run must not count.
    QFile::remove(statusFile(slot));
    if (!startStream(m_StartAll.hostAddress, slot, m_StartAll.slotList.value(slot).toMap())) {
        finishStartAll(tr("Stream %1 could not start.").arg(slot + 1));
        return;
    }
    m_StartAll.started++;
    // Generous: the host may retry a busy start (503) for up to 45 seconds.
    m_StartAll.deadline = QDateTime::currentMSecsSinceEpoch() + 90000;
    m_StartAll.status = tr("Starting stream %1… the next one follows once it shows a picture.").arg(slot + 1);
    emit startAllChanged();
    m_StartAllTimer->start();
}

void MultiScreenController::pollStartAll()
{
    if (!m_StartAll.active) {
        m_StartAllTimer->stop();
        return;
    }
    const int slot = m_StartAll.current;
    if (QFile::exists(statusFile(slot)) &&
            QSettings(statusFile(slot), QSettings::IniFormat).value("state").toString() == "streaming") {
        m_StartAllTimer->stop();
        startAllNext();
        return;
    }
    if (m_Streams.value(slot) == nullptr) {
        finishStartAll(tr("Stream %1 ended before it showed a picture; the others were not started.").arg(slot + 1));
        return;
    }
    if (QDateTime::currentMSecsSinceEpoch() > m_StartAll.deadline) {
        finishStartAll(tr("Stream %1 showed no picture within 90 seconds; the others were not started.").arg(slot + 1));
    }
}

void MultiScreenController::cancelStartAll()
{
    if (m_StartAll.active) {
        finishStartAll(tr("Canceled; running streams keep running."));
    }
}

void MultiScreenController::finishStartAll(const QString& status)
{
    if (m_StartAllTimer != nullptr) {
        m_StartAllTimer->stop();
    }
    m_StartAll.active = false;
    m_StartAll.current = -1;
    m_StartAll.queue.clear();
    m_StartAll.status = status;
    emit startAllChanged();
}

// A stream window's shortcut wrote a request into its stream-status.ini.
void MultiScreenController::pollRequests()
{
    bool anyRunning = false;
    for (int slot = 0; slot < m_Streams.size(); slot++) {
        if (m_Streams.at(slot) == nullptr || !QFile::exists(statusFile(slot))) {
            anyRunning = anyRunning || m_Streams.at(slot) != nullptr;
            continue;
        }
        anyRunning = true;
        QSettings status(statusFile(slot), QSettings::IniFormat);
        status.beginGroup("request");
        const qint64 id = status.value("id", 0).toLongLong();
        // Only new requests from this run of the stream.
        if (id <= m_LastRequest.value(slot, 0) || id < m_StreamStarted.value(slot, 0)) {
            continue;
        }
        m_LastRequest[slot] = id;
        const QString action = status.value("action").toString();
        const int value = status.value("value").toInt();
        qInfo() << "Stream" << slot + 1 << "asks the panel:" << action << value;
        if (action == "stopAll") {
            stopAll();
        }
        else if (action == "sound") {
            emit soundRequested(slot);
        }
        else if (action == "reconnect") {
            emit restartRequested(slot);
        }
        else if (action == "panel") {
            emit panelRequested();
        }
        else if (action == "screen") {
            const int target = value - 1;
            if (m_Streams.value(target) == nullptr) {
                continue;
            }
            // The mouse to the middle of that stream's screen, and the
            // stream asked to come to the front.
            if (QScreen* screen = QGuiApplication::screens().value(m_StreamScreens.value(target, -1))) {
                QCursor::setPos(screen, screen->geometry().center());
            }
            QDir().mkpath(controlDir(target));
            QSettings control(controlFile(target), QSettings::IniFormat);
            control.setValue("focus", QDateTime::currentMSecsSinceEpoch());
            control.sync();
        }
    }
    if (!anyRunning && m_RequestTimer != nullptr) {
        m_RequestTimer->stop();
    }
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

// ---- Automatic pairing through the pairing service ------------------------

namespace {
// How long the browser sign-in may take.
constexpr int LOGIN_TIMEOUT_MS = 5 * 60 * 1000;
// The service keeps a sign-in for 15 minutes; reuse it a little shorter.
constexpr qint64 SESSION_REUSE_MS = 14 * 60 * 1000;
// The pairing service's default port.
constexpr int PAIR_SERVICE_PORT = 47900;

QString randomHex(int bytes)
{
    QByteArray data(bytes, Qt::Uninitialized);
    for (int i = 0; i < bytes; i++) {
        data[i] = char(QRandomGenerator::system()->bounded(256));
    }
    return QString::fromLatin1(data.toHex());
}

QString trimmedServiceUrl(QString url)
{
    url = url.trimmed();
    while (url.endsWith('/')) {
        url.chop(1);
    }
    return url;
}

// Where a slot's stream window goes on this client.
QRect slotScreenRect(const QVariantMap& config)
{
    const QList<QScreen*> screens = QGuiApplication::screens();
    const int index = config.value("screen", -1).toInt();
    QScreen* screen = index >= 0 && index < screens.size() ? screens.at(index) : QGuiApplication::primaryScreen();
    if (screen == nullptr) {
        return {};
    }
    // Physical pixels: the host's displays use the streams' pixel sizes.
    const QRect logical = screen->geometry();
    const qreal ratio = screen->devicePixelRatio();
    return QRect(qRound(logical.x() * ratio), qRound(logical.y() * ratio),
                 qRound(logical.width() * ratio), qRound(logical.height() * ratio));
}

struct Placement {
    int slot;
    int anchor;
    QString edge;
    QString alignment;
};

// Vibepollo places a display that has no placement to the right of the
// host's physical monitors; every other display goes where its placement
// says. A placement reaching left of that first display would overlap the
// physical monitors, and Windows refuses an overlapping topology (503 "The
// composed display topology did not apply"). So the root is the leftmost
// (then topmost) stream, and every placement is checked: one that would end
// up left of the root is replaced by "right of the rightmost placed display".
//
// Returns placements for every slot but the root; root returns that slot.
QList<Placement> computePlacements(const QVariantList& slotList, int* rootOut = nullptr)
{
    QList<QRect> rects;
    for (const QVariant& config : slotList) {
        rects.append(slotScreenRect(config.toMap()));
    }

    int root = -1;
    for (int slot = 0; slot < rects.size(); slot++) {
        const QRect r = rects.at(slot);
        if (r.isEmpty()) {
            continue;
        }
        if (root < 0 || r.left() < rects.at(root).left() ||
                (r.left() == rects.at(root).left() && r.top() < rects.at(root).top())) {
            root = slot;
        }
    }
    if (rootOut != nullptr) {
        *rootOut = root;
    }
    if (root < 0) {
        return {};
    }

    // Where each placed display ends up on the host, relative to the root
    // (the root at x = 0), as Vibepollo's place_relative computes it.
    QHash<int, QRect> hostRect;
    hostRect.insert(root, QRect(QPoint(0, 0), rects.at(root).size()));

    QList<int> placed {root};
    QList<int> open;
    for (int slot = 0; slot < rects.size(); slot++) {
        if (slot != root && !rects.at(slot).isEmpty()) {
            open.append(slot);
        }
    }

    auto placeRelative = [](const QRect& anchor, const QSize& size, const QString& edge, const QString& alignment) {
        int x = anchor.x(), y = anchor.y();
        if (edge == "left") x = anchor.x() - size.width();
        if (edge == "right") x = anchor.x() + anchor.width();
        if (edge == "above") y = anchor.y() - size.height();
        if (edge == "below") y = anchor.y() + anchor.height();
        if (edge == "left" || edge == "right") {
            y = alignment == "start" ? anchor.y() : alignment == "end" ? anchor.y() + anchor.height() - size.height()
                                                                         : anchor.y() + (anchor.height() - size.height()) / 2;
        }
        else {
            x = alignment == "start" ? anchor.x() : alignment == "end" ? anchor.x() + anchor.width() - size.width()
                                                                         : anchor.x() + (anchor.width() - size.width()) / 2;
        }
        return QRect(QPoint(x, y), size);
    };

    QList<Placement> result;
    while (!open.isEmpty()) {
        Placement best {-1, -1, QString(), QString()};
        qint64 bestDistance = std::numeric_limits<qint64>::max();
        for (int slot : std::as_const(open)) {
            const QRect r = rects.at(slot);
            for (int anchor : std::as_const(placed)) {
                const QRect a = rects.at(anchor);
                // Gap between the rectangles on each side; the side with the
                // smallest non-negative gap wins (negative: they overlap).
                struct Side { QString edge; qint64 gap; };
                const QList<Side> sides {
                    {"right", qint64(r.left()) - (a.left() + a.width())},
                    {"left", qint64(a.left()) - (r.left() + r.width())},
                    {"below", qint64(r.top()) - (a.top() + a.height())},
                    {"above", qint64(a.top()) - (r.top() + r.height())},
                };
                QString edge;
                qint64 gap = std::numeric_limits<qint64>::max();
                for (const Side& side : sides) {
                    if (side.gap >= -2 && side.gap < gap) {
                        edge = side.edge;
                        gap = std::max<qint64>(side.gap, 0);
                    }
                }
                if (edge.isEmpty()) {
                    // Same screen as the anchor: put it to the right.
                    edge = "right";
                    gap = std::numeric_limits<qint64>::max() / 2;
                }
                // Far apart along the other axis counts as farther away.
                const bool horizontal = edge == "left" || edge == "right";
                const qint64 offset = horizontal ? qAbs(qint64(r.center().y()) - a.center().y())
                                                 : qAbs(qint64(r.center().x()) - a.center().x());
                const qint64 distance = gap * 4 + offset;
                if (distance < bestDistance) {
                    bestDistance = distance;
                    const int startDiff = horizontal ? qAbs(r.top() - a.top()) : qAbs(r.left() - a.left());
                    const int endDiff = horizontal ? qAbs((r.top() + r.height()) - (a.top() + a.height()))
                                                   : qAbs((r.left() + r.width()) - (a.left() + a.width()));
                    const int centerDiff = horizontal ? qAbs(r.center().y() - a.center().y())
                                                      : qAbs(r.center().x() - a.center().x());
                    const QString alignment = startDiff <= endDiff && startDiff <= centerDiff ? "start"
                                              : endDiff <= centerDiff ? "end" : "center";
                    best = {slot, anchor, edge, alignment};
                }
            }
        }
        if (best.slot < 0) {
            break;
        }

        QRect host = placeRelative(hostRect.value(best.anchor), rects.at(best.slot).size(), best.edge, best.alignment);
        bool overlaps = host.left() < 0;
        for (auto it = hostRect.cbegin(); it != hostRect.cend() && !overlaps; ++it) {
            overlaps = host.intersects(it.value());
        }
        if (overlaps) {
            // Never left of the root (the physical monitors are there) and
            // never on top of another stream: next to the rightmost one.
            int rightmost = root;
            for (auto it = hostRect.cbegin(); it != hostRect.cend(); ++it) {
                if (it.value().right() > hostRect.value(rightmost).right()) rightmost = it.key();
            }
            best.anchor = rightmost;
            best.edge = "right";
            best.alignment = "start";
            host = placeRelative(hostRect.value(rightmost), rects.at(best.slot).size(), best.edge, best.alignment);
        }
        hostRect.insert(best.slot, host);
        result.append(best);
        placed.append(best.slot);
        open.removeAll(best.slot);
    }
    return result;
}
}

QString MultiScreenController::pairServiceUrl(const QString& hostUuid, const QString& hostAddress) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    const QString stored = settings.value(hostUuid + "/pairService").toString();
    if (!stored.isEmpty() || hostAddress.isEmpty()) {
        return stored;
    }
    // The service runs next to Vibepollo, so the host's own address is the
    // natural default.
    const QUrl address(QStringLiteral("http://") + hostAddress);
    QUrl url;
    url.setScheme("http");
    url.setHost(address.host().isEmpty() ? hostAddress : address.host());
    url.setPort(PAIR_SERVICE_PORT);
    return url.toString();
}

void MultiScreenController::setPairServiceUrl(const QString& hostUuid, const QString& url)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.setValue(hostUuid + "/pairService", trimmedServiceUrl(url));
}

QString MultiScreenController::slotDeviceUuid(const QString& hostUuid, int slot) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    return settings.value(QString("%1/deviceUuid%2").arg(hostUuid).arg(slot)).toString();
}

void MultiScreenController::setSlotDeviceUuid(const QString& hostUuid, int slot, const QString& uuid)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.setValue(QString("%1/deviceUuid%2").arg(hostUuid).arg(slot), uuid);
}

void MultiScreenController::setAutoPairStatus(const QString& status)
{
    m_AutoPair.status = status;
    emit autoPairChanged();
}

bool MultiScreenController::autoPair(const QString& hostAddress, const QString& hostUuid,
                                     const QString& serviceUrl, const QVariantList& slotList)
{
    return startServiceTask(hostAddress, hostUuid, serviceUrl, slotList, true);
}

bool MultiScreenController::arrangeDisplays(const QString& hostAddress, const QString& hostUuid,
                                            const QString& serviceUrl, const QVariantList& slotList)
{
    return startServiceTask(hostAddress, hostUuid, serviceUrl, slotList, false);
}

bool MultiScreenController::startServiceTask(const QString& hostAddress, const QString& hostUuid, const QString& serviceUrl,
                                             const QVariantList& slotList, bool pair)
{
    const QString url = trimmedServiceUrl(serviceUrl);
    const QUrl parsed(url);
    if (m_AutoPair.active || m_PairProcess != nullptr || hostAddress.isEmpty() || !parsed.isValid() ||
            (parsed.scheme() != "http" && parsed.scheme() != "https") || parsed.host().isEmpty()) {
        return false;
    }

    QList<int> queue;
    if (pair) {
        for (int slot = 0; slot < slotList.size(); slot++) {
            const QString state = m_SlotStates.value(slot).toString();
            if (m_Streams.value(slot) == nullptr && state != "paired" && state != "offline") {
                queue.append(slot);
            }
        }
    }

    m_AutoPair = AutoPair();
    m_AutoPair.active = true;
    m_AutoPair.serviceUrl = url;
    m_AutoPair.hostAddress = hostAddress;
    m_AutoPair.hostUuid = hostUuid;
    m_AutoPair.slotList = slotList;
    m_AutoPair.queue = queue;
    // Always end with a check-in: it makes this device the active one (and
    // arranges its displays when there are several).
    m_AutoPair.arrange = !slotList.isEmpty();

    if (queue.isEmpty() && !m_AutoPair.arrange) {
        finishAutoPair(QString());
        return true;
    }

    if (m_ServiceTokenUrl == url && !m_ServiceToken.isEmpty() &&
            QDateTime::currentMSecsSinceEpoch() < m_ServiceTokenExpiry) {
        m_AutoPair.token = m_ServiceToken;
        QTimer::singleShot(0, this, &MultiScreenController::fetchDeviceToken);
        return true;
    }
    if (queue.isEmpty() && !deviceToken(hostUuid, url).isEmpty()) {
        // Arranging needs no browser: the device token is enough.
        m_AutoPair.token = deviceToken(hostUuid, url);
        QTimer::singleShot(0, this, &MultiScreenController::autoPairNext);
        return true;
    }

    // The browser comes back to this loopback address with the session
    // token; the random state ties that answer to this request.
    m_LoginServer = new QTcpServer(this);
    if (!m_LoginServer->listen(QHostAddress::LocalHost, 0)) {
        finishAutoPair(tr("Could not wait for the sign-in: %1").arg(m_LoginServer->errorString()));
        return true;
    }
    connect(m_LoginServer, &QTcpServer::newConnection, this, &MultiScreenController::onLoginConnection);

    m_LoginTimer = new QTimer(this);
    m_LoginTimer->setSingleShot(true);
    connect(m_LoginTimer, &QTimer::timeout, this, [this] {
        finishAutoPair(tr("The sign-in in the browser did not finish in time."));
    });
    m_LoginTimer->start(LOGIN_TIMEOUT_MS);

    m_AutoPair.loginState = randomHex(16);
    QUrl login(url + "/login");
    QUrlQuery query;
    query.addQueryItem("redirect_uri", QString("http://127.0.0.1:%1/callback").arg(m_LoginServer->serverPort()));
    query.addQueryItem("state", m_AutoPair.loginState);
    login.setQuery(query);

    setAutoPairStatus(tr("Sign in in the browser window…"));
    if (!QDesktopServices::openUrl(login)) {
        finishAutoPair(tr("Could not open the browser for %1").arg(login.toString()));
    }
    return true;
}

void MultiScreenController::onLoginConnection()
{
    while (m_LoginServer != nullptr && m_LoginServer->hasPendingConnections()) {
        QTcpSocket* socket = m_LoginServer->nextPendingConnection();
        connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        connect(socket, &QTcpSocket::readyRead, this, [this, socket] {
            // Only the request line matters: GET /callback?token=...&state=... HTTP/1.1
            if (!socket->canReadLine()) {
                return;
            }
            const QList<QByteArray> parts = socket->readLine().trimmed().split(' ');
            const QUrl target(QString::fromLatin1(parts.value(1)));
            const QUrlQuery query(target);

            bool accepted = false;
            QString pageText;
            if (parts.value(0) == "GET" && target.path() == "/callback" && m_AutoPair.active &&
                    m_AutoPair.token.isEmpty() && !m_AutoPair.loginState.isEmpty() &&
                    query.queryItemValue("state") == m_AutoPair.loginState) {
                const QString error = query.queryItemValue("error", QUrl::FullyDecoded);
                if (!error.isEmpty()) {
                    pageText = tr("Sign-in failed: %1").arg(error.toHtmlEscaped());
                    QTimer::singleShot(0, this, [this, error] { finishAutoPair(tr("Sign-in failed: %1").arg(error)); });
                }
                else if (!query.queryItemValue("token").isEmpty()) {
                    m_AutoPair.token = query.queryItemValue("token", QUrl::FullyDecoded);
                    m_ServiceToken = m_AutoPair.token;
                    m_ServiceTokenUrl = m_AutoPair.serviceUrl;
                    m_ServiceTokenExpiry = QDateTime::currentMSecsSinceEpoch() + SESSION_REUSE_MS;
                    accepted = true;
                    pageText = tr("Signed in. Moonlight pairs your streams now; you can close this tab.");
                }
            }
            if (pageText.isEmpty()) {
                pageText = tr("This link is not valid (any more).");
            }

            const QByteArray body = "<!doctype html><meta charset=utf-8><title>Moonlight</title>"
                                    "<body style=\"font-family:sans-serif;margin:3em\"><h2>Moonlight</h2><p>" +
                                    pageText.toUtf8() + "</p></body>";
            socket->write("HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\n"
                          "Connection: close\r\nContent-Length: " + QByteArray::number(body.size()) + "\r\n\r\n" + body);
            socket->disconnectFromHost();

            if (accepted) {
                m_LoginTimer->stop();
                m_LoginServer->close();
                QTimer::singleShot(0, this, &MultiScreenController::fetchDeviceToken);
            }
        });
    }
}

void MultiScreenController::postService(const QString& serviceUrl, const QString& token, const QString& path,
                                        const QVariantMap& body,
                                        const std::function<void(const QVariantMap&, const QString&, int)>& done)
{
    if (m_Network == nullptr) {
        m_Network = new QNetworkAccessManager(this);
    }
    QNetworkRequest request(QUrl(serviceUrl + path));
    request.setHeader(QNetworkRequest::ContentTypeHeader, "application/json");
    request.setRawHeader("Authorization", "Bearer " + token.toUtf8());
    request.setTransferTimeout(30000);
    QNetworkReply* reply = m_Network->post(request, QJsonDocument(QJsonObject::fromVariantMap(body)).toJson(QJsonDocument::Compact));
    connect(reply, &QNetworkReply::finished, this, [reply, done] {
        reply->deleteLater();
        const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const QVariantMap answer = QJsonDocument::fromJson(reply->readAll()).object().toVariantMap();
        if (reply->error() != QNetworkReply::NoError) {
            const QString message = answer.value("error").toString();
            done(answer, message.isEmpty() ? reply->errorString() : message, status);
            return;
        }
        done(answer, QString(), status);
    });
}

void MultiScreenController::servicePost(const QString& path, const QVariantMap& body,
                                        const std::function<void(const QVariantMap&, const QString&)>& done)
{
    const QString token = m_AutoPair.token;
    postService(m_AutoPair.serviceUrl, token, path, body, [this, token, done](const QVariantMap& answer, const QString& error, int status) {
        if (status == 401) {
            // The sign-in ran out: the next attempt signs in again.
            if (token == m_ServiceToken) {
                m_ServiceToken.clear();
            }
            if (token == deviceToken(m_AutoPair.hostUuid, m_AutoPair.serviceUrl)) {
                setDeviceToken(m_AutoPair.hostUuid, m_AutoPair.serviceUrl, QString());
            }
        }
        done(answer, error);
    });
}

QString MultiScreenController::installationId()
{
    QSettings settings;
    QString id = settings.value(SER_MULTISCREEN "/installationId").toString();
    if (id.isEmpty()) {
        id = randomHex(16);
        settings.setValue(SER_MULTISCREEN "/installationId", id);
    }
    return id;
}

QString MultiScreenController::deviceToken(const QString& hostUuid, const QString& serviceUrl) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);
    // A token belongs to the service that issued it.
    if (settings.value("deviceTokenService").toString() != trimmedServiceUrl(serviceUrl)) {
        return QString();
    }
    return settings.value("deviceToken").toString();
}

void MultiScreenController::setDeviceToken(const QString& hostUuid, const QString& serviceUrl, const QString& token)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);
    if (token.isEmpty()) {
        settings.remove("deviceToken");
        settings.remove("deviceTokenService");
    }
    else {
        settings.setValue("deviceToken", token);
        settings.setValue("deviceTokenService", trimmedServiceUrl(serviceUrl));
    }
}

void MultiScreenController::fetchDeviceToken()
{
    if (!m_AutoPair.active) {
        return;
    }
    if (!deviceToken(m_AutoPair.hostUuid, m_AutoPair.serviceUrl).isEmpty()) {
        autoPairNext();
        return;
    }
    // After this one sign-in the device checks in by itself whenever the
    // panel opens.
    servicePost("/api/device-token", {{"installation_id", installationId()}, {"label", QSysInfo::machineHostName()}},
                [this](const QVariantMap& answer, const QString& error) {
        if (!m_AutoPair.active) {
            return;
        }
        if (error.isEmpty()) {
            setDeviceToken(m_AutoPair.hostUuid, m_AutoPair.serviceUrl, answer.value("device_token").toString());
        }
        // Without a device token pairing still works; only the automatic
        // check-in waits for the next sign-in.
        autoPairNext();
    });
}

void MultiScreenController::setDeviceStatus(const QString& state, const QString& text)
{
    m_DeviceState = state;
    m_DeviceStatus = text;
    emit deviceStatusChanged();
}

QVariantMap MultiScreenController::checkinBody(const QString& hostUuid, const QVariantList& slotList) const
{
    // Each stream's device on the host: its UUID when known, else the name
    // it pairs under (stream 1: this computer's name).
    QVariantList devices;
    for (int slot = 0; slot < slotList.size(); slot++) {
        devices.append(QVariantMap {
            {"uuid", slotDeviceUuid(hostUuid, slot)},
            {"name", slot == 0 ? QSysInfo::machineHostName() : deviceName(slot)},
        });
    }
    QVariantList placements;
    int root = -1;
    for (const Placement& placement : computePlacements(slotList, &root)) {
        placements.append(QVariantMap {
            {"device", placement.slot},
            {"anchor", placement.anchor},
            {"edge", placement.edge},
            {"alignment", placement.alignment},
        });
    }
    return {
        {"installation_id", installationId()},
        {"label", QSysInfo::machineHostName()},
        {"devices", devices},
        {"placements", placements},
        // The leftmost stream keeps no placement: Vibepollo then puts it right
        // of the physical monitors and the others follow it.
        {"unplaced", root >= 0 ? QVariantList {root} : QVariantList {}},
    };
}

void MultiScreenController::applyCheckinAnswer(const QString& hostUuid, const QVariantMap& answer)
{
    const QVariantList uuids = answer.value("uuids").toList();
    for (int slot = 0; slot < uuids.size(); slot++) {
        if (!uuids.at(slot).toString().isEmpty()) {
            setSlotDeviceUuid(hostUuid, slot, uuids.at(slot).toString());
        }
    }
    const int disabled = answer.value("disabled").toList().size();
    if (disabled > 0) {
        setDeviceStatus("switched", tr("This device is active now; %n display(s) of other devices were disabled in Vibepollo.", "", disabled));
    }
    else {
        setDeviceStatus("active", tr("This device is the active one."));
    }
}

void MultiScreenController::checkIn(const QString& hostAddress, const QString& hostUuid,
                                    const QString& serviceUrl, const QVariantList& slotList, bool force)
{
    const QString url = trimmedServiceUrl(serviceUrl.isEmpty() ? pairServiceUrl(hostUuid, hostAddress) : serviceUrl);
    const QString token = deviceToken(hostUuid, url);
    if (url.isEmpty() || token.isEmpty()) {
        setDeviceStatus("signin", tr("Sign in once with Pair automatically; afterwards this device takes over by itself when you open this page."));
        return;
    }
    QVariantMap body = checkinBody(hostUuid, slotList);
    body["force"] = force;
    postService(url, token, "/api/checkin", body,
                [this, hostUuid, url](const QVariantMap& answer, const QString& error, int status) {
        if (status == 409 && answer.value("busy").toBool()) {
            setDeviceStatus("busy", tr("%1 is streaming from this PC right now. Taking over ends its streams.")
                                        .arg(answer.value("active_label").toString()));
            return;
        }
        if (status == 401) {
            setDeviceToken(hostUuid, url, QString());
            setDeviceStatus("signin", tr("The sign-in of this device ran out. Sign in again with Pair automatically."));
            return;
        }
        if (!error.isEmpty()) {
            setDeviceStatus("error", tr("The pairing service did not answer: %1").arg(error));
            return;
        }
        applyCheckinAnswer(hostUuid, answer);
    });
}

void MultiScreenController::autoPairNext()
{
    if (!m_AutoPair.active) {
        return;
    }
    if (m_AutoPair.queue.isEmpty()) {
        if (m_AutoPair.arrange) {
            sendLayout();
        }
        else {
            finishAutoPair(QString());
        }
        return;
    }

    const int slot = m_AutoPair.queue.first();
    // The name the host lists this identity under. Stream 1 is this
    // Moonlight's own pairing, so it gets the computer's name.
    const QString name = slot == 0 ? QSysInfo::machineHostName() : deviceName(slot);
    setAutoPairStatus(tr("Pairing stream %1…").arg(slot + 1));
    setSlotState(slot, "pairing");

    servicePost("/api/pair/start", {{"device_name", name}, {"installation_id", installationId()}}, [this, slot, name](const QVariantMap& answer, const QString& error) {
        if (!m_AutoPair.active) {
            return;
        }
        if (!error.isEmpty()) {
            setSlotState(slot, "unpaired");
            finishAutoPair(tr("The pairing service refused stream %1: %2").arg(slot + 1).arg(error));
            return;
        }
        const QString pin = answer.value("pin").toString();
        const QString passphrase = answer.value("passphrase").toString();
        m_AutoPair.pairingId = answer.value("pairing_id").toString();
        if (pin.length() != 4 || passphrase.isEmpty()) {
            setSlotState(slot, "unpaired");
            finishAutoPair(tr("The pairing service sent no one-time PIN."));
            return;
        }

        if (slot == 0 && findComputer(m_AutoPair.hostUuid) != nullptr) {
            // Stream 1 is this Moonlight's own pairing: pair it in this
            // process, so the PC list stores the host's certificate.
            pairMain(m_AutoPair.hostUuid, pin, passphrase, [this](const QString& error) {
                if (!m_AutoPair.active) {
                    return;
                }
                if (!error.isEmpty()) {
                    servicePost("/api/pair/cancel", {{"pairing_id", m_AutoPair.pairingId}}, [](const QVariantMap&, const QString&) {});
                    finishAutoPair(tr("Stream %1 could not pair: %2").arg(1).arg(error));
                    return;
                }
                autoPairFinishSlot(0);
            });
            return;
        }

        if (slot > 0) {
            QSettings identity(settingsFile(slot), QSettings::IniFormat);
            identity.setValue("multiscreen/deviceName", name);
        }

        // `pair` with a one-time PIN runs without a window. The passphrase goes
        // through the environment, not the process list.
        m_PairProcess = new QProcess(this);
        m_PairingSlot = slot;
        emit pairingSlotChanged();
        QProcessEnvironment environment = QProcessEnvironment::systemEnvironment();
        environment.insert("MOONLIGHT_OTP_PASSPHRASE", passphrase);
        m_PairProcess->setProcessEnvironment(environment);
        m_PairProcess->setProcessChannelMode(QProcess::MergedChannels);

        auto ended = [this, slot](int result, const QString& output) {
            if (m_PairProcess == nullptr) {
                return;
            }
            m_PairProcess->deleteLater();
            m_PairProcess = nullptr;
            m_PairingSlot = -1;
            emit pairingSlotChanged();
            if (result == 4) {
                // Paired before: hand the unused one-time PIN back.
                servicePost("/api/pair/cancel", {{"pairing_id", m_AutoPair.pairingId}}, [](const QVariantMap&, const QString&) {});
                setSlotState(slot, "paired");
                m_AutoPair.queue.removeFirst();
                autoPairNext();
                return;
            }
            if (result != 0) {
                // Free the host for the next attempt instead of waiting for
                // the one-time PIN to expire.
                servicePost("/api/pair/cancel", {{"pairing_id", m_AutoPair.pairingId}}, [](const QVariantMap&, const QString&) {});
                setSlotState(slot, "unpaired");
                finishAutoPair(output.isEmpty() ? tr("Stream %1 could not pair.").arg(slot + 1)
                                                : tr("Stream %1 could not pair: %2").arg(slot + 1).arg(output));
                return;
            }
            autoPairFinishSlot(slot);
        };
        connect(m_PairProcess, &QProcess::finished, this, [this, ended](int exitCode, QProcess::ExitStatus status) {
            const QString output = QString::fromLocal8Bit(m_PairProcess->readAll()).trimmed().split('\n').last().trimmed();
            ended(status == QProcess::NormalExit ? exitCode : 1, output);
        });
        connect(m_PairProcess, &QProcess::errorOccurred, this, [ended](QProcess::ProcessError error) {
            if (error == QProcess::FailedToStart) {
                ended(1, QString());
            }
        });
        m_PairProcess->start(QCoreApplication::applicationFilePath(),
                             identityArgs(slot) + QStringList {"pair", m_AutoPair.hostAddress, "--pin", pin});
    });
}

void MultiScreenController::autoPairFinishSlot(int slot)
{
    setAutoPairStatus(tr("Giving stream %1 its permissions…").arg(slot + 1));
    servicePost("/api/pair/finish", {{"pairing_id", m_AutoPair.pairingId}}, [this, slot](const QVariantMap& answer, const QString& error) {
        if (!m_AutoPair.active) {
            return;
        }
        setSlotState(slot, "paired");
        if (!error.isEmpty()) {
            finishAutoPair(tr("Stream %1 is paired, but its permissions could not be set: %2. "
                              "Give it Launch and input under Devices in Vibepollo.").arg(slot + 1).arg(error));
            return;
        }
        // Remember which host device this identity is, for the display layout.
        setSlotDeviceUuid(m_AutoPair.hostUuid, slot, answer.value("uuid").toString());
        m_AutoPair.queue.removeFirst();
        m_AutoPair.paired++;
        autoPairNext();
    });
}

void MultiScreenController::sendLayout()
{
    setAutoPairStatus(tr("Arranging the displays…"));
    // The check-in makes this device the active one and sets its arrangement.
    servicePost("/api/checkin", checkinBody(m_AutoPair.hostUuid, m_AutoPair.slotList),
                [this](const QVariantMap& answer, const QString& error) {
        if (!m_AutoPair.active) {
            return;
        }
        if (answer.value("busy").toBool()) {
            // Paired, but another device streams: leave it to the user.
            setDeviceStatus("busy", tr("%1 is streaming from this PC right now. Taking over ends its streams.")
                                        .arg(answer.value("active_label").toString()));
            finishAutoPair(QString());
            return;
        }
        if (!error.isEmpty()) {
            finishAutoPair(tr("The displays could not be arranged: %1").arg(error));
            return;
        }
        applyCheckinAnswer(m_AutoPair.hostUuid, answer);
        m_AutoPair.arranged = true;
        finishAutoPair(QString());
    });
}

void MultiScreenController::cancelAutoPair()
{
    if (m_AutoPair.active) {
        finishAutoPair(tr("Canceled"));
    }
}

void MultiScreenController::finishAutoPair(const QString& error)
{
    if (!m_AutoPair.active) {
        return;
    }
    m_AutoPair.active = false;
    m_AutoPair.token.clear();
    if (m_LoginTimer != nullptr) {
        m_LoginTimer->stop();
        m_LoginTimer->deleteLater();
        m_LoginTimer = nullptr;
    }
    if (m_LoginServer != nullptr) {
        m_LoginServer->close();
        m_LoginServer->deleteLater();
        m_LoginServer = nullptr;
    }
    if (!error.isEmpty()) {
        m_AutoPair.status = error;
    }
    else if (m_AutoPair.paired > 0) {
        m_AutoPair.status = m_AutoPair.arranged
            ? tr("%n stream(s) paired; displays arranged in Vibepollo.", "", m_AutoPair.paired)
            : tr("%n stream(s) paired.", "", m_AutoPair.paired);
    }
    else {
        m_AutoPair.status = m_AutoPair.arranged
            ? tr("Every stream is paired; displays arranged in Vibepollo.")
            : tr("Every stream is paired already.");
    }
    emit autoPairChanged();
    emit autoPairFinished(error);
}
