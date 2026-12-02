#include "multistream.h"

#include <QCommandLineParser>
#include <QCoreApplication>
#include <QDir>
#include <QGuiApplication>
#include <QProcess>
#include <QRegularExpression>
#include <QScreen>
#include <QStandardPaths>
#include <QTimer>

#include <cstdio>

namespace CliMultiStream
{

static const char* const kDescription =
    "\n"
    "Streams one host across several screens of this computer.\n"
    "\n"
    "Every screen runs its own Moonlight process with its own paired client\n"
    "identity. The first screen streams the main app; every further screen\n"
    "streams the host's Remote Monitor app (Vibepollo), which adds a virtual\n"
    "display to the host desktop.\n"
    "\n"
    "Pair once:   moonlight multi <host> --screens 0,1,2 --pair\n"
    "Then stream: moonlight multi <host> --screens 0,1,2\n"
    "\n"
    "Options after -- are passed to every 'moonlight stream' process, for\n"
    "example: moonlight multi <host> --screens 0,1 -- --1440 --fps 120\n"
    "Defaults added unless given after --: --display-mode borderless,\n"
    "--absolute-mouse, and per screen its own resolution and refresh rate\n"
    "(change them with --resolutions and --fps).";

[[noreturn]] static void fail(const QCommandLineParser& parser, const QString& message)
{
    fprintf(stderr, "%s\n\n%s", qPrintable(message), qPrintable(parser.helpText()));
    exit(1);
}

Options MultiCommandLineParser::parse(const QStringList& args)
{
    QCommandLineParser parser;
    parser.setSingleDashWordOptionMode(QCommandLineParser::ParseAsLongOptions);
    parser.setApplicationDescription(kDescription);
    parser.addHelpOption();
    parser.addPositionalArgument("multi", "Stream across several screens");
    parser.addPositionalArgument("host", "Host computer name, UUID, or IP address", "<host>");
    parser.addOption({"screens", "Comma-separated screen indexes, one per stream, the main app first "
                                 "(see 'moonlight screens'). Default: every screen.", "list"});
    parser.addOption({"app", "App for the first screen. Default: Desktop.", "name", "Desktop"});
    parser.addOption({"monitor-app", "App for every further screen. Default: Remote Monitor.",
                      "name", "Remote Monitor"});
    parser.addOption({"profile-dir", "Directory holding one client identity per screen.", "dir"});
    parser.addOption({"pair", "Pair every screen's client identity with the host, then exit."});
    parser.addOption({"pin", "4 digit pairing PIN to use with --pair.", "pin"});
    parser.addOption({"delay", "Seconds to wait before starting each further screen. Default: 8.",
                      "seconds", "8"});
    parser.addOption({"keep-monitors", "Keep monitor streams running when the main stream ends."});
    parser.addOption({"resolutions", "Comma-separated resolution per screen: native or <width>x<height>. "
                                     "Default: native for every screen.", "list"});
    parser.addOption({"fps", "Comma-separated frame rate per screen: native or a number. "
                             "Default: native for every screen.", "list"});
    parser.addOption({"config-dir", "Ignored for multi; use --profile-dir.", "dir"});

    if (!parser.parse(args)) {
        fail(parser, parser.errorText());
    }
    if (parser.isSet("help")) {
        fputs(qPrintable(parser.helpText()), stdout);
        exit(0);
    }
    if (!parser.unknownOptionNames().isEmpty()) {
        fail(parser, QString("Unknown options: %1").arg(parser.unknownOptionNames().join(", ")));
    }

    Options options;

    // Everything after "--" arrives as positional arguments behind the host.
    const QStringList posArgs = parser.positionalArguments();
    int actionIndex = -1;
    for (int i = 0; i < posArgs.size() && actionIndex < 0; i++) {
        if (posArgs.at(i).compare("multi", Qt::CaseInsensitive) == 0) {
            actionIndex = i;
        }
    }
    if (actionIndex < 0 || posArgs.size() < actionIndex + 2) {
        fail(parser, "Host not provided");
    }
    options.host = posArgs.at(actionIndex + 1);
    options.streamArgs = posArgs.mid(actionIndex + 2);

    if (parser.isSet("screens")) {
        for (const QString& part : parser.value("screens").split(',', Qt::SkipEmptyParts)) {
            bool ok = false;
            const int index = part.trimmed().toInt(&ok);
            if (!ok || index < 0) {
                fail(parser, QString("Invalid screen index: %1").arg(part));
            }
            if (options.screens.contains(index)) {
                fail(parser, QString("Screen %1 is listed twice").arg(index));
            }
            options.screens.append(index);
        }
    }
    else {
        for (int i = 0; i < QGuiApplication::screens().size(); i++) {
            options.screens.append(i);
        }
    }
    if (options.screens.isEmpty()) {
        fail(parser, "No screens to stream to");
    }

    options.mainApp = parser.value("app");
    options.monitorApp = parser.value("monitor-app");
    options.profileRoot = parser.isSet("profile-dir") ?
        QDir(parser.value("profile-dir")).absolutePath() :
        Launcher::defaultProfileRoot();
    options.pairOnly = parser.isSet("pair");
    options.pin = parser.value("pin");
    if (!options.pin.isEmpty() && options.pin.length() != 4) {
        fail(parser, "PIN must be 4 digits");
    }
    bool ok = false;
    options.startDelaySeconds = parser.value("delay").toInt(&ok);
    if (!ok || options.startDelaySeconds < 0) {
        fail(parser, QString("Invalid delay: %1").arg(parser.value("delay")));
    }
    options.keepMonitors = parser.isSet("keep-monitors");

    static const QRegularExpression resolutionPattern("^(native|\\d+x\\d+)$", QRegularExpression::CaseInsensitiveOption);
    static const QRegularExpression fpsPattern("^(native|\\d+)$", QRegularExpression::CaseInsensitiveOption);
    for (const QString& value : parser.value("resolutions").split(',', Qt::SkipEmptyParts)) {
        if (!resolutionPattern.match(value.trimmed()).hasMatch()) {
            fail(parser, QString("Invalid resolution: %1").arg(value));
        }
        options.resolutions.append(value.trimmed().toLower());
    }
    for (const QString& value : parser.value("fps").split(',', Qt::SkipEmptyParts)) {
        if (!fpsPattern.match(value.trimmed()).hasMatch() || value.trimmed() == "0") {
            fail(parser, QString("Invalid frame rate: %1").arg(value));
        }
        options.fps.append(value.trimmed().toLower());
    }
    return options;
}

int listScreens()
{
    const QList<QScreen*> screens = QGuiApplication::screens();
    QScreen* primary = QGuiApplication::primaryScreen();
    for (int i = 0; i < screens.size(); i++) {
        QScreen* screen = screens.at(i);
        const QRect geometry = screen->geometry();
        const QSize pixels = geometry.size() * screen->devicePixelRatio();
        fprintf(stdout, "%d: %s  %dx%d at (%d,%d), %dx%d px, %.0f Hz%s\n",
                i,
                qPrintable(screen->name()),
                geometry.width(), geometry.height(),
                geometry.x(), geometry.y(),
                pixels.width(), pixels.height(),
                screen->refreshRate(),
                screen == primary ? "  [primary]" : "");
    }
    fflush(stdout);
    return 0;
}

Launcher::Launcher(Options options, QObject* parent)
    : QObject(parent),
      m_Options(std::move(options))
{
}

QString Launcher::profileDir(const Options& options, int slot)
{
    return profileDir(options.profileRoot, slot);
}

QString Launcher::profileDir(const QString& profileRoot, int slot)
{
    // Identities belong to slots, not screens, so moving a stream to another
    // screen does not require pairing again.
    return QDir(profileRoot).filePath(QString("client-%1").arg(slot + 1));
}

QString Launcher::defaultProfileRoot()
{
    return QStandardPaths::writableLocation(QStandardPaths::AppDataLocation) + "/multiscreen";
}

bool Launcher::start()
{
    if (m_Options.pairOnly) {
        m_ExitCode = pairAll();
        return false;
    }

    m_Children.fill(nullptr, m_Options.screens.size());
    if (startSlot(0) == nullptr) {
        m_ExitCode = 1;
        return false;
    }
    if (m_Options.screens.size() > 1) {
        // Let each session come up before the host adds the next display.
        QTimer::singleShot(m_Options.startDelaySeconds * 1000, this, [this] { startMonitors(1); });
    }
    return true;
}

int Launcher::pairAll()
{
    const QString program = QCoreApplication::applicationFilePath();
    for (int slot = 0; slot < m_Options.screens.size(); slot++) {
        fprintf(stdout, "Pairing client %d of %d (%s). Enter the PIN Moonlight shows "
                        "in the host's web UI.\n",
                slot + 1, static_cast<int>(m_Options.screens.size()),
                qPrintable(profileDir(m_Options, slot)));
        fflush(stdout);

        QStringList args {"--config-dir", profileDir(m_Options, slot), "pair", m_Options.host};
        if (!m_Options.pin.isEmpty()) {
            args << "--pin" << m_Options.pin;
        }
        QProcess child;
        child.setProcessChannelMode(QProcess::ForwardedChannels);
        child.start(program, args);
        if (!child.waitForStarted() || !child.waitForFinished(-1)) {
            fprintf(stderr, "Unable to run Moonlight for pairing: %s\n", qPrintable(child.errorString()));
            return 1;
        }
        if (child.exitStatus() != QProcess::NormalExit || child.exitCode() != 0) {
            fprintf(stderr, "Pairing client %d failed.\n", slot + 1);
            return 1;
        }
    }
    return 0;
}

void Launcher::startMonitors(int slot)
{
    if (m_Stopping || slot >= m_Options.screens.size()) {
        return;
    }
    startSlot(slot);
    // One screen after another: the host sets up one stream at a time.
    if (slot + 1 < m_Options.screens.size()) {
        QTimer::singleShot(m_Options.startDelaySeconds * 1000, this, [this, slot] { startMonitors(slot + 1); });
    }
}

static bool hasOption(const QStringList& args, const QStringList& names)
{
    for (const QString& arg : args) {
        QString name = arg;
        while (name.startsWith('-')) {
            name.remove(0, 1);
        }
        name = name.section('=', 0, 0);
        if (names.contains(name, Qt::CaseInsensitive)) {
            return true;
        }
    }
    return false;
}

QProcess* Launcher::startSlot(int slot)
{
    const QString app = slot == 0 ? m_Options.mainApp : m_Options.monitorApp;
    QStringList args {
        "--config-dir", profileDir(m_Options, slot),
        "stream", m_Options.host, app,
        "--screen", QString::number(m_Options.screens.at(slot)),
    };
    if (!hasOption(m_Options.streamArgs, {"display-mode"})) {
        // Borderless windows let the cursor move between screens.
        args << "--display-mode" << "borderless";
    }
    // Each stream asks for its own screen's mode unless told otherwise, so
    // the host creates a matching virtual display.
    QScreen* screen = QGuiApplication::screens().value(m_Options.screens.at(slot));
    if (screen == nullptr) {
        // Unknown screen: the window opens on the primary one.
        screen = QGuiApplication::primaryScreen();
    }
    const QString resolution = m_Options.resolutions.value(slot, "native");
    if (!hasOption(m_Options.streamArgs, {"resolution", "720", "1080", "1440", "4K"})) {
        if (resolution != "native") {
            args << "--resolution" << resolution;
        }
        else if (screen != nullptr) {
            const QSize pixels = screen->geometry().size() * screen->devicePixelRatio();
            args << "--resolution" << QString("%1x%2").arg(pixels.width() & ~1).arg(pixels.height() & ~1);
        }
    }
    const QString fps = m_Options.fps.value(slot, "native");
    if (!hasOption(m_Options.streamArgs, {"fps"})) {
        if (fps != "native") {
            args << "--fps" << fps;
        }
        else if (screen != nullptr && qRound(screen->refreshRate()) > 0) {
            args << "--fps" << QString::number(qRound(screen->refreshRate()));
        }
    }
    if (!hasOption(m_Options.streamArgs, {"absolute-mouse", "no-absolute-mouse"})) {
        // Relative mouse capture would trap the cursor on one screen.
        args << "--absolute-mouse";
    }
    args << m_Options.streamArgs;

    auto child = new QProcess(this);
    child->setProcessChannelMode(QProcess::ForwardedChannels);
    connect(child, &QProcess::finished, this, [this, slot](int exitCode, QProcess::ExitStatus status) {
        onChildFinished(slot, status == QProcess::NormalExit ? exitCode : 1);
    });
    connect(child, &QProcess::errorOccurred, this, [this, slot, child](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart) {
            fprintf(stderr, "Unable to start stream %d: %s\n", slot + 1, qPrintable(child->errorString()));
            onChildFinished(slot, 1);
        }
    });

    fprintf(stdout, "Stream %d: \"%s\" on screen %d\n", slot + 1, qPrintable(app), m_Options.screens.at(slot));
    fflush(stdout);

    m_Children[slot] = child;
    m_Running++;
    child->start(QCoreApplication::applicationFilePath(), args);
    return child;
}

void Launcher::onChildFinished(int slot, int exitCode)
{
    if (m_Children.value(slot) == nullptr) {
        return;
    }
    m_Children[slot]->deleteLater();
    m_Children[slot] = nullptr;
    m_Running--;

    if (slot == 0) {
        m_ExitCode = exitCode;
        if (!m_Options.keepMonitors) {
            m_Stopping = true;
            for (QProcess* child : std::as_const(m_Children)) {
                if (child != nullptr) {
                    // Closing the window ends the stream; the host keeps or
                    // releases the monitor according to its own settings.
                    child->terminate();
                }
            }
        }
    }

    if (m_Running == 0) {
        emit finished(m_ExitCode);
    }
}

}
