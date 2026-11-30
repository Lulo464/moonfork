#include "multiscreencontroller.h"

#include "cli/multistream.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
#include <QProcess>
#include <QScreen>
#include <QSettings>

#define SER_MULTISCREEN "multiscreen"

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

    QVariantMap selection;
    selection["screens"] = screens;
    selection["mainApp"] = settings.value("mainApp", "Desktop").toString();
    selection["monitorApp"] = settings.value("monitorApp", "Remote Monitor").toString();
    selection["keepMonitors"] = settings.value("keepMonitors", false).toBool();
    return selection;
}

void MultiScreenController::saveSelection(const QString& hostUuid, const QVariantMap& selection)
{
    QStringList screens;
    for (const QVariant& value : selection.value("screens").toList()) {
        screens.append(QString::number(value.toInt()));
    }

    QSettings settings;
    settings.beginGroup(SER_MULTISCREEN);
    settings.beginGroup(hostUuid);
    settings.setValue("screens", screens);
    settings.setValue("mainApp", selection.value("mainApp", "Desktop").toString());
    settings.setValue("monitorApp", selection.value("monitorApp", "Remote Monitor").toString());
    settings.setValue("keepMonitors", selection.value("keepMonitors", false).toBool());
}

QString MultiScreenController::profileRoot() const
{
    return QDir::toNativeSeparators(CliMultiStream::Launcher::defaultProfileRoot());
}

bool MultiScreenController::isSlotPaired(const QString& hostUuid, int slot) const
{
    // A slot's Moonlight runs with --config-dir, which stores its settings
    // as <dir>/<organization>/<application>.ini.
    const QString file = QDir(CliMultiStream::Launcher::profileDir(CliMultiStream::Launcher::defaultProfileRoot(), slot))
                             .filePath(QCoreApplication::organizationName() + "/" +
                                       QCoreApplication::applicationName() + ".ini");
    if (!QFile::exists(file)) {
        return false;
    }

    QSettings settings(file, QSettings::IniFormat);
    for (const char* group : {"hostsbackup", "hosts"}) {
        const int count = settings.beginReadArray(group);
        for (int i = 0; i < count; i++) {
            settings.setArrayIndex(i);
            if (settings.value("uuid").toString().compare(hostUuid, Qt::CaseInsensitive) == 0 &&
                !settings.value("srvcert").toByteArray().isEmpty()) {
                settings.endArray();
                return true;
            }
        }
        settings.endArray();
    }
    return false;
}

bool MultiScreenController::pairSlot(const QString& hostAddress, int slot)
{
    if (m_PairProcess != nullptr || hostAddress.isEmpty() || slot < 0) {
        return false;
    }

    m_PairProcess = new QProcess(this);
    m_PairingSlot = slot;
    emit pairingSlotChanged();

    connect(m_PairProcess, &QProcess::finished, this, [this] {
        const int slot = m_PairingSlot;
        m_PairProcess->deleteLater();
        m_PairProcess = nullptr;
        m_PairingSlot = -1;
        emit pairingSlotChanged();
        emit pairingFinished(slot);
    });
    connect(m_PairProcess, &QProcess::errorOccurred, this, [this](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart && m_PairProcess != nullptr) {
            const int slot = m_PairingSlot;
            m_PairProcess->deleteLater();
            m_PairProcess = nullptr;
            m_PairingSlot = -1;
            emit pairingSlotChanged();
            emit pairingFinished(slot);
        }
    });

    m_PairProcess->start(QCoreApplication::applicationFilePath(), {
        "--config-dir", CliMultiStream::Launcher::profileDir(CliMultiStream::Launcher::defaultProfileRoot(), slot),
        "pair", hostAddress,
    });
    return true;
}

void MultiScreenController::cancelPairing()
{
    if (m_PairProcess != nullptr) {
        m_PairProcess->terminate();
    }
}

bool MultiScreenController::start(const QString& hostAddress, const QVariantMap& selection)
{
    QStringList screens;
    for (const QVariant& value : selection.value("screens").toList()) {
        screens.append(QString::number(value.toInt()));
    }
    if (hostAddress.isEmpty() || screens.isEmpty()) {
        emit startFailed(tr("Select at least one screen."));
        return false;
    }

    QStringList args {
        "multi", hostAddress,
        "--screens", screens.join(','),
        "--app", selection.value("mainApp", "Desktop").toString(),
        "--monitor-app", selection.value("monitorApp", "Remote Monitor").toString(),
    };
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
