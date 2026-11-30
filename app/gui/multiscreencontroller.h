#pragma once

#include <QObject>
#include <QVariantList>
#include <QVariantMap>

class QProcess;

// Backs MultiScreenDialog.qml. Streaming itself happens in `moonlight multi`
// (see cli/multistream.h), which this starts as a separate process so the UI
// stays usable while the streams run.
class MultiScreenController : public QObject
{
    Q_OBJECT

    // Slot whose identity is pairing right now, or -1.
    Q_PROPERTY(int pairingSlot READ pairingSlot NOTIFY pairingSlotChanged)
    Q_PROPERTY(QVariantList screens READ screens NOTIFY screensChanged)
    // Live pairing state per slot, as the host reports it: "checking",
    // "paired", "unpaired", "offline" or "error". Empty before a check.
    Q_PROPERTY(QVariantList slotStates READ slotStates NOTIFY slotStatesChanged)

public:
    explicit MultiScreenController(QObject* parent = nullptr);

    int pairingSlot() const { return m_PairingSlot; }
    QVariantList slotStates() const { return m_SlotStates; }

    // Every screen: index, name, model, x, y, width, height (logical),
    // pixelWidth, pixelHeight, refreshRate, primary.
    QVariantList screens() const;

    // The last choice for a host: {screens: [int], resolutions: [string],
    // fps: [string], mainApp, monitorApp, keepMonitors, startDelay}. Per-slot
    // values are "native" or an explicit value; startDelay is the number of
    // seconds before each further screen starts.
    Q_INVOKABLE QVariantMap loadSelection(const QString& hostUuid) const;
    Q_INVOKABLE void saveSelection(const QString& hostUuid, const QVariantMap& selection);

    // Asks the host, for each of the first slotCount identities, whether it
    // is paired. Results arrive through slotStates.
    Q_INVOKABLE void checkSlots(const QString& hostAddress, int slotCount);

    // Pairs one slot's identity. Moonlight opens a window with the PIN.
    Q_INVOKABLE bool pairSlot(const QString& hostAddress, int slot);
    // Throws the slot's identity away and pairs a new one. For a host that
    // no longer accepts the old identity; the old entry stays in the host's
    // device list until removed there.
    Q_INVOKABLE bool repairSlot(const QString& hostAddress, int slot);
    Q_INVOKABLE void cancelPairing();

    Q_INVOKABLE bool start(const QString& hostAddress, const QVariantMap& selection);

    // The name a slot pairs under, as shown in the host's device list.
    Q_INVOKABLE QString deviceName(int slot) const;

signals:
    void pairingSlotChanged();
    void pairingFinished(int slot);
    void screensChanged();
    void slotStatesChanged();
    void startFailed(const QString& message);

private:
    void setSlotState(int slot, const QString& state);
    QString settingsFile(int slot) const;

    QProcess* m_PairProcess = nullptr;
    int m_PairingSlot = -1;
    QVariantList m_SlotStates;
    // Bumped per checkSlots() so results of an older check are dropped.
    int m_CheckGeneration = 0;
    QList<QProcess*> m_CheckProcesses;
};
