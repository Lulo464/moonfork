#pragma once

#include <QList>

#include <functional>
#include <QObject>
#include <QHash>
#include <QVariantList>
#include <QStringList>
#include <QVariantMap>

class ComputerManager;
class NvComputer;
class QNetworkAccessManager;
class QProcess;
class QTcpServer;
class QTimer;

// Backs the multi-screen panel (MultiScreenView.qml). Every stream ("slot")
// runs as its own `moonlight stream` process, because moonlight-common-c
// holds one connection per process. Stream 1 uses this Moonlight's own
// pairing; every further stream has its own client identity (--config-dir),
// because Vibepollo allows one normal stream plus one Remote Monitor per
// paired client. The
// panel starts, stops and mutes each stream by hand.
class MultiScreenController : public QObject
{
    Q_OBJECT

    // Slot whose identity is pairing right now, or -1.
    Q_PROPERTY(int pairingSlot READ pairingSlot NOTIFY pairingSlotChanged)
    Q_PROPERTY(QVariantList screens READ screens NOTIFY screensChanged)
    // Live pairing state per slot, as the host reports it: "checking",
    // "paired", "unpaired", "offline", "error" or "pairing". Empty before a check.
    Q_PROPERTY(QVariantList slotStates READ slotStates NOTIFY slotStatesChanged)
    // Per slot: whether its stream process runs.
    Q_PROPERTY(QVariantList runningSlots READ runningSlots NOTIFY runningSlotsChanged)
    // Whether "Start all" runs, and what it does right now.
    Q_PROPERTY(bool startingAll READ startingAll NOTIFY startAllChanged)
    Q_PROPERTY(QString startAllStatus READ startAllStatus NOTIFY startAllChanged)
    // Whether automatic pairing (autoPair) runs, and what it does right now.
    Q_PROPERTY(bool autoPairing READ autoPairing NOTIFY autoPairChanged)
    Q_PROPERTY(QString autoPairStatus READ autoPairStatus NOTIFY autoPairChanged)
    // The last check-in with the pairing service: "" (none yet), "active",
    // "switched" (this device took over), "busy" (another device streams;
    // checkIn with force takes over), "signin" (needs one sign-in) or
    // "error"; deviceStatus says it in words.
    Q_PROPERTY(QString deviceState READ deviceState NOTIFY deviceStatusChanged)
    Q_PROPERTY(QString deviceStatus READ deviceStatus NOTIFY deviceStatusChanged)

public:
    explicit MultiScreenController(QObject* parent = nullptr);
    ~MultiScreenController() override;

    int pairingSlot() const { return m_PairingSlot; }
    bool autoPairing() const { return m_AutoPair.active; }
    bool startingAll() const { return m_StartAll.active; }
    QString startAllStatus() const { return m_StartAll.status; }
    QString autoPairStatus() const { return m_AutoPair.status; }
    QString deviceState() const { return m_DeviceState; }
    QString deviceStatus() const { return m_DeviceStatus; }
    QVariantList slotStates() const { return m_SlotStates; }
    QVariantList runningSlots() const;

    // Every screen: index, name, model, x, y, width, height (logical),
    // pixelWidth, pixelHeight, refreshRate, primary.
    QVariantList screens() const;

    // The streams configured for a host, in order. Each is a map:
    //   screen: int, app: string,
    //   resolution: "native" | "settings" | "<w>x<h>",
    //   fps: "native" | "settings" | "<n>",
    //   displayMode: "borderless" | "fullscreen" | "windowed" | "settings",
    //   absoluteMouse: bool, muted: bool, bitrateMbps: int (0: automatic),
    //   codec: "settings" | "auto" | "H.264" | "HEVC" | "AV1" | "PyroWave",
    //   decoder: "settings" | "auto" | "hardware" | "software",
    //   audioConfig: "settings" | "stereo" | "5.1-surround" | "7.1-surround",
    //   captureKeys: "settings" | "never" | "fullscreen" | "always",
    //   hdr, yuv444, vsync, framePacing, vrr, performanceOverlay,
    //   multiController: "settings" | "on" | "off"
    // "settings" leaves the value to the slot's own Moonlight settings.
    Q_INVOKABLE QVariantList loadSlots(const QString& hostUuid) const;
    Q_INVOKABLE void saveSlots(const QString& hostUuid, const QVariantList& slotList);
    Q_INVOKABLE QVariantMap defaultSlot(int slot) const;

    // Asks the host, for each of the first slotCount identities, whether it
    // is paired. Results arrive through slotStates. Running slots are skipped.
    Q_INVOKABLE void checkSlots(const QString& hostAddress, int slotCount);

    // Pairs one slot's identity. Moonlight opens a window with the PIN.
    Q_INVOKABLE bool pairSlot(const QString& hostAddress, int slot);
    // Throws the slot's identity away and pairs a new one.
    Q_INVOKABLE bool repairSlot(const QString& hostAddress, int slot);
    // Pairs stream 1 (this Moonlight's own pairing) with a PIN typed into
    // Vibepollo, inside this process so the PC list learns of it. Returns
    // the PIN to show, or "" when the host is unknown or busy. The end:
    // pairingFinished(0).
    Q_INVOKABLE QString pairMainWithPin(const QString& hostUuid);

    void setComputerManager(ComputerManager* manager) { m_ComputerManager = manager; }

    // Automatic pairing through the pairing service (tools/pairing-service):
    // the user signs in once in the browser (OIDC, e.g. Pocket ID), the
    // service gets a one-time PIN from Vibepollo per identity and gives the
    // new device its permissions. Pairs every slot that is not paired yet,
    // then sends the display arrangement (see arrangeDisplays). slotList is
    // the panel's slot configuration. Progress: autoPairStatus; the end:
    // autoPairFinished.
    Q_INVOKABLE bool autoPair(const QString& hostAddress, const QString& hostUuid,
                              const QString& serviceUrl, const QVariantList& slotList);
    // Tells Vibepollo where each stream's display sits relative to the
    // others (Devices → Arrange client displays), as the client's screens
    // are arranged. Signs in first unless a recent sign-in is still valid.
    Q_INVOKABLE bool arrangeDisplays(const QString& hostAddress, const QString& hostUuid,
                                     const QString& serviceUrl, const QVariantList& slotList);
    Q_INVOKABLE void cancelAutoPair();
    // Tells the pairing service that this device is the one in use now, with
    // the device token from an earlier sign-in (no browser): the service
    // disables the displays of the other Moonlight devices in Vibepollo and
    // sets this device's arrangement. Without a token it only reports that
    // one sign-in is needed (deviceState "signin").
    // While another Moonlight device streams, the service refuses (state
    // "busy") unless force is set.
    Q_INVOKABLE void checkIn(const QString& hostAddress, const QString& hostUuid,
                             const QString& serviceUrl, const QVariantList& slotList, bool force = false);
    // The pairing service URL stored for a host; without one, the service on
    // the host itself: http://<host address>:47900.
    Q_INVOKABLE QString pairServiceUrl(const QString& hostUuid, const QString& hostAddress) const;
    Q_INVOKABLE void setPairServiceUrl(const QString& hostUuid, const QString& url);

    Q_INVOKABLE bool startStream(const QString& hostAddress, int slot, const QVariantMap& config);
    Q_INVOKABLE void stopStream(int slot);
    // Starts every stream that does not run yet, one after another: the next
    // only once the previous shows a picture (stream-status.ini written by
    // the stream), so the host is never asked for two at once.
    Q_INVOKABLE bool startAll(const QString& hostAddress, const QVariantList& slotList);
    Q_INVOKABLE void cancelStartAll();
    Q_INVOKABLE void stopAll();
    // Takes effect within about a second, also while the stream runs.
    Q_INVOKABLE void setMuted(int slot, bool muted);

    // Opens Moonlight's full UI with this slot's identity, for every setting
    // the panel does not show (bitrate, codec, HDR, audio, input, ...).
    Q_INVOKABLE bool openSlotSettings(int slot);

    // The name a slot pairs under, as shown in the host's device list.
    Q_INVOKABLE QString deviceName(int slot) const;
    // A running stream's figures of the last second (fps, receivedFps,
    // targetFps, mbps, rttMs, decodeMs, droppedPercent); empty when it has
    // reported none for a few seconds.
    Q_INVOKABLE QVariantMap liveStats(int slot) const;

signals:
    void pairingSlotChanged();
    void pairingFinished(int slot);
    void screensChanged();
    void slotStatesChanged();
    void runningSlotsChanged();
    void streamFinished(int slot, int exitCode);
    void streamFailed(int slot, const QString& message);
    void autoPairChanged();
    void startAllChanged();
    void deviceStatusChanged();
    // error is empty on success.
    void autoPairFinished(const QString& error);
    // Shortcuts pressed in a stream window (see Session::requestPanelAction).
    void soundRequested(int slot);
    void restartRequested(int slot);
    void panelRequested();

private:
    struct AutoPair {
        bool active = false;
        QString status;
        QString serviceUrl;
        QString hostAddress;
        QString hostUuid;
        QVariantList slotList;
        QString loginState;
        QString token;
        QString pairingId;
        QList<int> queue;
        bool arrange = false;
        bool arranged = false;
        int paired = 0;
    };

    bool startServiceTask(const QString& hostAddress, const QString& hostUuid, const QString& serviceUrl,
                          const QVariantList& slotList, bool pair);
    void setAutoPairStatus(const QString& status);
    void finishAutoPair(const QString& error);
    void onLoginConnection();
    void autoPairNext();
    void autoPairFinishSlot(int slot);
    void sendLayout();
    void fetchDeviceToken();
    // The check-in request: this installation, its devices and placements.
    QVariantMap checkinBody(const QString& hostUuid, const QVariantList& slotList) const;
    void applyCheckinAnswer(const QString& hostUuid, const QVariantMap& answer);
    void setDeviceStatus(const QString& state, const QString& text);
    static QString installationId();
    QString deviceToken(const QString& hostUuid, const QString& serviceUrl) const;
    void setDeviceToken(const QString& hostUuid, const QString& serviceUrl, const QString& token);
    void postService(const QString& serviceUrl, const QString& token, const QString& path, const QVariantMap& body,
                     const std::function<void(const QVariantMap&, const QString&, int)>& done);
    // The host's device UUID for a slot's identity, as the pairing service
    // reported it, or empty.
    QString slotDeviceUuid(const QString& hostUuid, int slot) const;
    void setSlotDeviceUuid(const QString& hostUuid, int slot, const QString& uuid);
    // POSTs JSON to the pairing service with the session token.
    void servicePost(const QString& path, const QVariantMap& body,
                     const std::function<void(const QVariantMap&, const QString&)>& done);

    void setSlotState(int slot, const QString& state);
    QString slotDir(int slot) const;
    QString settingsFile(int slot) const;
    QString controlDir(int slot) const;
    QString controlFile(int slot) const;
    // --config-dir arguments for a slot's identity; empty for this Moonlight's own.
    QStringList identityArgs(int slot) const;

    QProcess* m_PairProcess = nullptr;
    int m_PairingSlot = -1;
    QVariantList m_SlotStates;
    // Bumped per checkSlots() so results of an older check are dropped.
    int m_CheckGeneration = 0;
    QList<QProcess*> m_CheckProcesses;
    QList<QProcess*> m_Streams;
    // Where each running stream's window is (screen index), and its start,
    // for the shortcut requests the streams write.
    QHash<int, int> m_StreamScreens;
    QHash<int, qint64> m_StreamStarted;
    QHash<int, qint64> m_LastRequest;
    QTimer* m_RequestTimer = nullptr;
    void pollRequests();

    AutoPair m_AutoPair;

    struct StartAll {
        bool active = false;
        QString status;
        QString hostAddress;
        QVariantList slotList;
        QList<int> queue;
        int current = -1;
        qint64 deadline = 0;
        int started = 0;
    };
    StartAll m_StartAll;
    QTimer* m_StartAllTimer = nullptr;
    void startAllNext();
    void pollStartAll();
    void finishStartAll(const QString& status);
    QString statusFile(int slot) const;
    // A sign-in stays usable for a while, so arranging displays after
    // pairing needs no second sign-in.
    QString m_ServiceToken;
    QString m_ServiceTokenUrl;
    qint64 m_ServiceTokenExpiry = 0;
    // Pairs stream 1 in this process; see pairMainWithPin.
    ComputerManager* m_ComputerManager = nullptr;
    QMetaObject::Connection m_MainPairing;
    NvComputer* findComputer(const QString& hostUuid) const;
    // Pairs stream 1 in this process. done(error) with "" on success.
    bool pairMain(const QString& hostUuid, const QString& pin, const QString& otpPassphrase,
                  const std::function<void(const QString&)>& done);
    QString m_DeviceState;
    QString m_DeviceStatus;
    QTcpServer* m_LoginServer = nullptr;
    QTimer* m_LoginTimer = nullptr;
    QNetworkAccessManager* m_Network = nullptr;
};
