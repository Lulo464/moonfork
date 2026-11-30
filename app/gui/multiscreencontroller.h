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

public:
    explicit MultiScreenController(QObject* parent = nullptr);

    int pairingSlot() const { return m_PairingSlot; }

    // Every screen: index, name, x, y, width, height (logical), pixelWidth,
    // pixelHeight, refreshRate, primary.
    QVariantList screens() const;

    // The last choice for a host: {screens: [int], mainApp, monitorApp, keepMonitors}.
    Q_INVOKABLE QVariantMap loadSelection(const QString& hostUuid) const;
    Q_INVOKABLE void saveSelection(const QString& hostUuid, const QVariantMap& selection);

    // Whether the client identity of a slot is paired with the host.
    Q_INVOKABLE bool isSlotPaired(const QString& hostUuid, int slot) const;

    // Pairs one slot's identity. Moonlight opens a window with the PIN.
    Q_INVOKABLE bool pairSlot(const QString& hostAddress, int slot);
    Q_INVOKABLE void cancelPairing();

    Q_INVOKABLE bool start(const QString& hostAddress, const QVariantMap& selection);

    Q_INVOKABLE QString profileRoot() const;

signals:
    void pairingSlotChanged();
    void pairingFinished(int slot);
    void screensChanged();
    void startFailed(const QString& message);

private:
    QProcess* m_PairProcess = nullptr;
    int m_PairingSlot = -1;
};
