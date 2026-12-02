#pragma once

#include <QObject>
#include <QNetworkAccessManager>
#include <QJsonArray>
#include <QJsonObject>

class AutoUpdateChecker : public QObject
{
    Q_OBJECT
    Q_PROPERTY(bool notifyPrereleases READ notifyPrereleases WRITE setNotifyPrereleases NOTIFY notifyPrereleasesChanged)
    // Windows: the update can be installed from within Moonlight.
    Q_PROPERTY(bool canInstall READ canInstall NOTIFY installStateChanged)
    // "" (idle), "downloading", "verifying", "starting" or "failed".
    Q_PROPERTY(QString installState READ installState NOTIFY installStateChanged)
    Q_PROPERTY(QString installError READ installError NOTIFY installStateChanged)
    // Ask with a popup whether to update when a check finds a new version.
    // On by default; "Never" in the popup turns it off.
    Q_PROPERTY(bool askToUpdate READ askToUpdate WRITE setAskToUpdate NOTIFY askToUpdateChanged)
    // The newest release on GitHub with a build for this platform, from the
    // last check ("" before one).
    Q_PROPERTY(QString latestVersion READ latestVersion NOTIFY checkStateChanged)
    // "" (not checked), "checking", "current", "available", "failed", or
    // "unsupported" (a development build, or no updates on this platform).
    Q_PROPERTY(QString checkState READ checkState NOTIFY checkStateChanged)
public:
    explicit AutoUpdateChecker(QObject *parent = nullptr);

    Q_INVOKABLE void start();
    bool notifyPrereleases() const;
    void setNotifyPrereleases(bool enabled);
    Q_INVOKABLE void dismissUpdate(const QString& version);
    bool askToUpdate() const;
    void setAskToUpdate(bool enabled);

    bool canInstall() const { return !m_InstallerUrl.isEmpty(); }
    QString installState() const { return m_InstallState; }
    QString installError() const { return m_InstallError; }
    QString latestVersion() const { return m_LatestVersion; }
    QString checkState() const { return m_CheckState; }
    // Downloads this fork's package for the announced update, checks its
    // SHA-256 against the digest GitHub lists for the asset, puts it in
    // place for this kind of install (Windows setup, Windows portable folder,
    // Linux AppImage) and starts Moonlight again.
    Q_INVOKABLE void installUpdate();

    // The repository updates come from.
    static constexpr const char* Repository = "Lulo464/moonfork";


signals:
    void onUpdateAvailable(QString newVersion, QString url);
    void notifyPrereleasesChanged();
    void askToUpdateChanged();
    // A check found a version to offer in the popup.
    void updatePrompt(QString newVersion);
    void installStateChanged();
    void checkStateChanged();

private slots:
    void handleUpdateCheckRequestFinished(QNetworkReply* reply);

private:
    friend class AutoUpdateCheckerTest;

    static QVector<int> installedWindowsVersion();
    // Whether another Moonlight process (a stream) runs.
    static bool otherMoonlightRunning();

    static bool parseVersion(const QString& string, QVector<int>& version, bool windowsProduct = true);

    static int compareVersion(const QVector<int>& version1, const QVector<int>& version2);

    static QJsonObject findUpdate(const QJsonArray& releases, const QVector<int>& currentVersion,
                                 const QString& platform, const QString& architecture, bool allowPrereleases = true);
    void requestPage();
    void stopCheck();
    void createNetworkManager();
    void finishSelection();
    void announce(const QJsonObject& release);
    static QJsonObject apiNightlyMetadata(const QJsonObject& release);
    static bool validNightlyMetadata(const QJsonObject& release, const QJsonObject& metadata);

    QString getPlatform();
    void setInstallState(const QString& state, const QString& error = QString());
    void setCheckState(const QString& state);
    // The Windows installer asset of a release: download URL and digest.
    static bool installerAsset(const QJsonObject& release, QString& url, QString& digest, QString& name);
    // A named asset of a release with an https GitHub URL and a SHA-256 digest.
    static bool releaseAsset(const QJsonObject& release, const QString& wanted, QString& url, QString& digest);
    // How this copy was installed: "setup" (Windows installer), "portable"
    // (Windows folder), "appimage", or "" (no in-app updates).
    static QString installKind();
    // The release asset that updates this kind of install, for a version.
    static QString packageName(const QString& kind, const QString& version);
    // Where the update goes, if this user may write there.
    static QString installTarget(const QString& kind);
    // Puts a verified download in place and starts Moonlight again.
    bool applyUpdate(const QByteArray& data, QString& error);
    // Whether data matches a GitHub asset digest ("sha256:<hex>").
    static bool digestMatches(const QByteArray& data, const QString& digest);

    QVector<int> m_CurrentVersionQuad;
    QNetworkAccessManager* m_Nam;
    QJsonArray m_Releases;
    QJsonObject m_Candidate;
    int m_Page = 1;
    bool m_Checking = false;
    QString m_InstallerUrl;
    QString m_InstallerDigest;
    QString m_InstallerName;
    QString m_InstallKind;
    QString m_PromptedVersion;
    QString m_InstallState;
    QString m_CheckState;
    QString m_LatestVersion;
    QString m_InstallError;
    QNetworkAccessManager* m_DownloadNam = nullptr;

};
