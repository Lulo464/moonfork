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

QVariantMap MultiScreenController::loadSelection(const QString& hostUuid) const
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);

    QVariantList screens;
    const QStringList saved = settings.value("screens").toStringList();
    const int screenCount = QGuiApplication::screens().size();
    for (const QString& value : saved) {
        bool ok = false;
        const int index = value.toInt(&ok);
        if (ok && index >= 0 && index < screenCount && !screens.contains(index)) {
            screens.append(index);
        }
    }
    if (screens.isEmpty()) {
        // Start with every screen, the primary one first.
        const QList<QScreen*> all = QGuiApplication::screens();
        const int primary = all.indexOf(QGuiApplication::primaryScreen());
        if (primary >= 0) {
            screens.append(primary);
        }
        for (int i = 0; i < all.size(); i++) {
            if (i != primary) {
                screens.append(i);
            }
        }
    }

    QVariantList resolutions;
    QVariantList fps;
    const QStringList savedResolutions = settings.value("resolutions").toStringList();
    const QStringList savedFps = settings.value("fps").toStringList();
    for (int slot = 0; slot < screens.size(); slot++) {
        resolutions.append(savedResolutions.value(slot, "native"));
        fps.append(savedFps.value(slot, "native"));
    }

    QVariantMap selection;
    selection["screens"] = screens;
    selection["resolutions"] = resolutions;
    selection["fps"] = fps;
    selection["mainApp"] = settings.value("mainApp", "Desktop").toString();
    selection["monitorApp"] = settings.value("monitorApp", "Remote Monitor").toString();
    selection["keepMonitors"] = settings.value("keepMonitors", false).toBool();
    selection["startDelay"] = qBound(0, settings.value("startDelay", 8).toInt(), 120);
    return selection;
}

static QStringList toStringList(const QVariant& value)
{
    QStringList result;
    for (const QVariant& entry : value.toList()) {
        result.append(entry.toString());
    }
    return result;
}

void MultiScreenController::saveSelection(const QString& hostUuid, const QVariantMap& selection)
{
    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);
    settings.setValue("screens", toStringList(selection.value("screens")));
    settings.setValue("resolutions", toStringList(selection.value("resolutions")));
    settings.setValue("fps", toStringList(selection.value("fps")));
    settings.setValue("mainApp", selection.value("mainApp", "Desktop").toString());
    settings.setValue("monitorApp", selection.value("monitorApp", "Remote Monitor").toString());
    settings.setValue("keepMonitors", selection.value("keepMonitors", false).toBool());
    settings.setValue("startDelay", qBound(0, selection.value("startDelay", 8).toInt(), 120));
}

QString MultiScreenController::settingsFile(int slot) const
{
    // A slot's Moonlight runs with --config-dir, which stores its settings
    // as <dir>/<organization>/<application>.ini.
    return QDir(Launcher::profileDir(Launcher::defaultProfileRoot(), slot))
        .filePath(QCoreApplication::organizationName() + "/" + QCoreApplication::applicationName() + ".ini");
}

QString MultiScreenController::deviceName(int slot) const
{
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

    m_SlotStates.clear();
    for (int slot = 0; slot < slotCount; slot++) {
        // No settings yet means no client identity: nothing to ask.
        m_SlotStates.append(QFile::exists(settingsFile(slot)) ? "checking" : "unpaired");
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
        process->start(QCoreApplication::applicationFilePath(), {
            "--config-dir", Launcher::profileDir(Launcher::defaultProfileRoot(), slot),
            "list", hostAddress,
        });
    }
}

bool MultiScreenController::pairSlot(const QString& hostAddress, int slot)
{
    if (m_PairProcess != nullptr || hostAddress.isEmpty() || slot < 0) {
        return false;
    }

    // Name this identity for the host's device list before it pairs.
    {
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

    m_PairProcess->start(QCoreApplication::applicationFilePath(), {
        "--config-dir", Launcher::profileDir(Launcher::defaultProfileRoot(), slot),
        "pair", hostAddress,
    });
    return true;
}

bool MultiScreenController::repairSlot(const QString& hostAddress, int slot)
{
    if (m_PairProcess != nullptr || hostAddress.isEmpty() || slot < 0) {
        return false;
    }
    // A new directory means a new certificate, so the host sees a new client.
    QDir(Launcher::profileDir(Launcher::defaultProfileRoot(), slot)).removeRecursively();
    return pairSlot(hostAddress, slot);
}

void MultiScreenController::cancelPairing()
{
    if (m_PairProcess != nullptr) {
        m_PairProcess->terminate();
    }
}

bool MultiScreenController::start(const QString& hostAddress, const QVariantMap& selection)
{
    const QStringList screens = toStringList(selection.value("screens"));
    if (hostAddress.isEmpty() || screens.isEmpty()) {
        emit startFailed(tr("Select at least one screen."));
        return false;
    }

    QStringList resolutions = toStringList(selection.value("resolutions"));
    QStringList fps = toStringList(selection.value("fps"));
    while (resolutions.size() < screens.size()) resolutions.append("native");
    while (fps.size() < screens.size()) fps.append("native");

    QStringList args {
        "multi", hostAddress,
        "--screens", screens.join(','),
        "--resolutions", resolutions.mid(0, screens.size()).join(','),
        "--fps", fps.mid(0, screens.size()).join(','),
        "--app", selection.value("mainApp", "Desktop").toString(),
        "--monitor-app", selection.value("monitorApp", "Remote Monitor").toString(),
    };
    args << "--delay" << QString::number(qBound(0, selection.value("startDelay", 8).toInt(), 120));
    if (selection.value("keepMonitors").toBool()) {
        args << "--keep-monitors";
    }

    // Detached, so the streams keep running if this window closes.
    if (!QProcess::startDetached(QCoreApplication::applicationFilePath(), args)) {
        emit startFailed(tr("Moonlight could not start the streams."));
        return false;
    }
    return true;
}
