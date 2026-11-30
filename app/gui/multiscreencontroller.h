#pragma once

#include <QList>
#include <QObject>
#include <QVariantList>
#include <QStringList>
#include <QVariantMap>

class QProcess;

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

public:
    explicit MultiScreenController(QObject* parent = nullptr);
    ~MultiScreenController() override;

    int pairingSlot() const { return m_PairingSlot; }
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

    Q_INVOKABLE bool startStream(const QString& hostAddress, int slot, const QVariantMap& config);
    Q_INVOKABLE void stopStream(int slot);
    Q_INVOKABLE void stopAll();
    // Takes effect within about a second, also while the stream runs.
    Q_INVOKABLE void setMuted(int slot, bool muted);

    // Opens Moonlight's full UI with this slot's identity, for every setting
    // the panel does not show (bitrate, codec, HDR, audio, input, ...).
    Q_INVOKABLE bool openSlotSettings(int slot);

    // The name a slot pairs under, as shown in the host's device list.
    Q_INVOKABLE QString deviceName(int slot) const;

signals:
    void pairingSlotChanged();
    void pairingFinished(int slot);
    void screensChanged();
    void slotStatesChanged();
    void runningSlotsChanged();
    void streamFinished(int slot, int exitCode);
    void streamFailed(int slot, const QString& message);

private:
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
};
