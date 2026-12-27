#pragma once
#include <QtCore>

inline QString managerPath() {
    auto overridePath = qEnvironmentVariable("KMONAD_MANAGER_BIN");
    if (QDir::isAbsolutePath(overridePath))
        return overridePath;
#ifdef Q_OS_WIN
    auto local = qEnvironmentVariable("LOCALAPPDATA") + "/kmonad-device-manager/bin";
#else
    auto local = QDir::homePath() + "/.local/bin";
#endif
    auto path = QStandardPaths::findExecutable("kmonad-device-manager", {local});
    return path.isEmpty() ? QStandardPaths::findExecutable("kmonad-device-manager") : path;
}

#ifdef Q_OS_WIN
inline QSettings loginSettings() {
    return QSettings("HKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Run",
                     QSettings::NativeFormat);
}
inline bool atLogin() { return loginSettings().contains("KMonadTray"); }
inline bool setLogin(bool enabled) {
    auto settings = loginSettings();
    if (enabled)
        settings.setValue("KMonadTray", "\"" + QDir::toNativeSeparators(QCoreApplication::applicationFilePath()) + "\"");
    else
        settings.remove("KMonadTray");
    settings.sync();
    return settings.status() == QSettings::NoError;
}
#else
inline QString loginFile() {
#ifdef Q_OS_MACOS
    return QDir::homePath() + "/Library/LaunchAgents/org.kmonad.tray.plist";
#else
    return QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation)
           + "/autostart/kmonad-tray.desktop";
#endif
}
inline bool atLogin() { return QFile::exists(loginFile()); }
inline bool setLogin(bool enabled) {
    if (!enabled)
        return QFile::remove(loginFile());
    auto exe = QCoreApplication::applicationFilePath();
#ifdef Q_OS_MACOS
    auto text = QString("<plist version=\"1.0\"><dict><key>Label</key><string>org.kmonad.tray</string>"
                        "<key>RunAtLoad</key><true/><key>ProgramArguments</key><array>"
                        "<string>%1</string></array></dict></plist>").arg(exe.toHtmlEscaped());
#else
    exe.replace("%", "%%").replace("\\", "\\\\\\\\").replace("\"", "\\\\\"")
       .replace("$", "\\\\$").replace("`", "\\\\`");
    if (exe.contains('\n') || exe.contains('\r'))
        return false;
    auto text = QString("[Desktop Entry]\nType=Application\nName=KMonad Tray\nExec=\"%1\"\n").arg(exe);
#endif
    QSaveFile file(loginFile());
    auto bytes = text.toUtf8();
    return QDir().mkpath(QFileInfo(loginFile()).absolutePath()) && file.open(QIODevice::WriteOnly)
           && file.write(bytes) == bytes.size() && file.commit();
}
#endif
