#include "multiscreencontroller.h"

#include "cli/multistream.h"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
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
#include <QUrlQuery>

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

// ---- Automatic pairing through the pairing service ------------------------

namespace {
// How long the browser sign-in may take.
constexpr int LOGIN_TIMEOUT_MS = 5 * 60 * 1000;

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
}

QString MultiScreenController::pairServiceUrl(const QString& hostUuid) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    const QString url = settings.value(hostUuid + "/pairService").toString();
    return url.isEmpty() ? settings.value("lastPairService").toString() : url;
}

void MultiScreenController::setPairServiceUrl(const QString& hostUuid, const QString& url)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.setValue(hostUuid + "/pairService", trimmedServiceUrl(url));
    if (!url.trimmed().isEmpty()) {
        settings.setValue("lastPairService", trimmedServiceUrl(url));
    }
}

void MultiScreenController::setAutoPairStatus(const QString& status)
{
    m_AutoPair.status = status;
    emit autoPairChanged();
}

bool MultiScreenController::autoPair(const QString& hostAddress, const QString& serviceUrl,
                                     const QString& hostName, int slotCount)
{
    const QString url = trimmedServiceUrl(serviceUrl);
    const QUrl parsed(url);
    if (m_AutoPair.active || m_PairProcess != nullptr || hostAddress.isEmpty() || !parsed.isValid() ||
            (parsed.scheme() != "http" && parsed.scheme() != "https") || parsed.host().isEmpty()) {
        return false;
    }

    QList<int> queue;
    for (int slot = 0; slot < slotCount; slot++) {
        const QString state = m_SlotStates.value(slot).toString();
        if (m_Streams.value(slot) == nullptr && state != "paired" && state != "offline") {
            queue.append(slot);
        }
    }

    m_AutoPair = AutoPair();
    m_AutoPair.active = true;
    m_AutoPair.serviceUrl = url;
    m_AutoPair.hostAddress = hostAddress;
    m_AutoPair.hostName = hostName;
    m_AutoPair.queue = queue;

    if (queue.isEmpty()) {
        // Every stream is paired already (or the host cannot be reached).
        finishAutoPair(QString());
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
                QTimer::singleShot(0, this, &MultiScreenController::autoPairNext);
            }
        });
    }
}

void MultiScreenController::servicePost(const QString& path, const QVariantMap& body,
                                        const std::function<void(const QVariantMap&, const QString&)>& done)
{
    if (m_Network == nullptr) {
        m_Network = new QNetworkAccessManager(this);
    }
    QNetworkRequest request(QUrl(m_AutoPair.serviceUrl + path));
    request.setHeader(QNetworkRequest::ContentTypeHeader, "application/json");
    request.setRawHeader("Authorization", "Bearer " + m_AutoPair.token.toUtf8());
    request.setTransferTimeout(30000);
    QNetworkReply* reply = m_Network->post(request, QJsonDocument(QJsonObject::fromVariantMap(body)).toJson(QJsonDocument::Compact));
    connect(reply, &QNetworkReply::finished, this, [reply, done] {
        reply->deleteLater();
        const QVariantMap answer = QJsonDocument::fromJson(reply->readAll()).object().toVariantMap();
        if (reply->error() != QNetworkReply::NoError) {
            const QString message = answer.value("error").toString();
            done(answer, message.isEmpty() ? reply->errorString() : message);
            return;
        }
        done(answer, QString());
    });
}

void MultiScreenController::autoPairNext()
{
    if (!m_AutoPair.active) {
        return;
    }
    if (m_AutoPair.queue.isEmpty()) {
        finishAutoPair(QString());
        return;
    }

    const int slot = m_AutoPair.queue.first();
    // The name the host lists this identity under. Stream 1 is this
    // Moonlight's own pairing, so it gets the computer's name.
    const QString name = slot == 0 ? QSysInfo::machineHostName() : deviceName(slot);
    setAutoPairStatus(tr("Pairing stream %1…").arg(slot + 1));
    setSlotState(slot, "pairing");

    servicePost("/api/pair/start", {{"device_name", name}}, [this, slot, name](const QVariantMap& answer, const QString& error) {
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
    servicePost("/api/pair/finish", {{"pairing_id", m_AutoPair.pairingId}}, [this, slot](const QVariantMap&, const QString& error) {
        if (!m_AutoPair.active) {
            return;
        }
        setSlotState(slot, "paired");
        if (!error.isEmpty()) {
            finishAutoPair(tr("Stream %1 is paired, but its permissions could not be set: %2. "
                              "Give it Launch and input under Devices in Vibepollo.").arg(slot + 1).arg(error));
            return;
        }
        m_AutoPair.queue.removeFirst();
        m_AutoPair.paired++;
        autoPairNext();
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
    if (error.isEmpty()) {
        m_AutoPair.status = m_AutoPair.paired > 0 ? tr("%n stream(s) paired.", "", m_AutoPair.paired)
                                                  : tr("Every stream is paired already.");
    }
    else {
        m_AutoPair.status = error;
    }
    emit autoPairChanged();
    emit autoPairFinished(error);
}
