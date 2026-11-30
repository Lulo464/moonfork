#pragma once

#include <QObject>
#include <QList>
#include <QString>
#include <QStringList>

class QProcess;

// Multi-screen streaming against a Vibepollo host.
//
// moonlight-common-c holds one connection per process, so every screen gets
// its own Moonlight process. Vibepollo allows one normal app plus one Remote
// Monitor per paired client, so every process also gets its own client
// identity (a separate --config-dir). Slot 0 streams the main app (Desktop by
// default); every further slot streams "Remote Monitor", which Vibepollo turns
// into an additional virtual display that extends the host desktop.
namespace CliMultiStream
{

struct Options
{
    QString host;
    // Qt screen index per slot, see `moonlight screens`.
    QList<int> screens;
    QString mainApp;
    QString monitorApp;
    QString profileRoot;
    // Only pair every slot's identity, then exit.
    bool pairOnly = false;
    QString pin;
    // Seconds between starting the main stream and the monitor streams.
    int startDelaySeconds = 3;
    // Keep monitor streams running after the main stream ends.
    bool keepMonitors = false;
    // Per slot: "native" (the screen's own size and refresh rate) or a
    // value. Missing entries count as "native".
    QStringList resolutions;
    QStringList fps;
    // Passed on to every `moonlight stream` child.
    QStringList streamArgs;
};

class MultiCommandLineParser
{
public:
    Options parse(const QStringList& args);
};

// Prints the screens --screen accepts. Returns the process exit code.
int listScreens();

class Launcher : public QObject
{
    Q_OBJECT

public:
    explicit Launcher(Options options, QObject* parent = nullptr);

    // Returns false if nothing could be started; the exit code is then set.
    bool start();
    int exitCode() const { return m_ExitCode; }

    static QString profileDir(const Options& options, int slot);
    static QString profileDir(const QString& profileRoot, int slot);
    static QString defaultProfileRoot();

signals:
    void finished(int exitCode);

private:
    int pairAll();
    QProcess* startSlot(int slot);
    void onChildFinished(int slot, int exitCode);
    void startMonitors();

    Options m_Options;
    QList<QProcess*> m_Children;
    int m_Running = 0;
    int m_ExitCode = 0;
    bool m_Stopping = false;
};

}
