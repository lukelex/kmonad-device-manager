#include "client.h"
#include <QtWidgets>

static QIcon keyboard(QColor badge) {
    QPixmap image(64, 64);
    image.fill(Qt::transparent);
    QPainter p(&image);
    p.setRenderHint(QPainter::Antialiasing);
    p.setBrush(QColor("#0f172a"));
    p.setPen(QPen(QColor("#38bdf8"), 4));
    p.drawRoundedRect(3, 12, 58, 40, 6, 6);
    p.setPen(Qt::white);
    p.setFont(QFont("Sans Serif", 20, QFont::Bold));
    p.drawText(image.rect(), Qt::AlignCenter, "K");
    p.setBrush(badge);
    p.setPen(QPen(QColor("#0f172a"), 3));
    p.drawEllipse(40, 39, 22, 22);
    return QIcon(image);
}

static QString menuText(QString s) {
    return s.simplified().replace("&", "&&");
}

class Tray : public QObject {
    QSystemTrayIcon icon;
    QMenu menu, mappings{"Mappings"};
    QList<QAction *> fallback;
    QTreeWidget popup;
    QPlainTextEdit diagnostics;
    Client client;
    View current;
    Alerts alerts;
    QElapsedTimer clock;
    QTimer tick;
    bool changing = false;

    void showPopup() {
        QPoint point = icon.geometry().isValid() ? icon.geometry().center() : QCursor::pos();
        auto screen = QGuiApplication::screenAt(point);
        auto bounds = (screen ? screen : QGuiApplication::primaryScreen())->availableGeometry();
        popup.resize(qMin(460, bounds.width()), qMin(bounds.height(), qBound(130, int(current.rows.size()) * 36 + 90, 420)));
        popup.move(qBound(bounds.left(), point.x() - popup.width()/2, bounds.right() - popup.width()+1),
                   qBound(bounds.top(), point.y(), bounds.bottom() - popup.height()+1));
        popup.show();
        popup.activateWindow();
        popup.setFocus();
    }

    void preferences(Action action) {
        changing = true;
        mappings.setEnabled(false);
        client.run(action.command, [this, action](QJsonObject data, QString error) {
            auto original = data["settings"].toObject();
            if (!error.isEmpty() || original.isEmpty() || !current.actions.contains(action)) {
                changing = false;
                client.refresh();
                QMessageBox::warning(nullptr, "Engine preferences", "Cannot read preferences for this mapping. Refresh and try again.");
                return;
            }
            QDialog dialog;
            dialog.setWindowTitle(action.label);
            QFormLayout form(&dialog);
            QCheckBox control("Request runtime control"), persist("Remember base layer and offset"), stats("Collect typing statistics");
            control.setChecked(original["control"].toBool());
            persist.setChecked(original["persist"].toBool());
            stats.setChecked(original["statistics"].toBool());
            form.addRow(&control);
            form.addRow(&persist);
            form.addRow(&stats);
            auto advanced = original;
            for (auto key : {"control", "persist", "statistics"}) advanced.remove(key);
            QPlainTextEdit editor;
            editor.setPlainText(QString::fromUtf8(QJsonDocument(advanced).toJson()));
            form.addRow("Automatic layers (JSON)", &editor);
            form.addRow(new QLabel("Saving restarts this keyboard. Use an empty object to clear automatic layers."));
            QDialogButtonBox buttons(QDialogButtonBox::Save | QDialogButtonBox::Cancel);
            form.addRow(&buttons);
            connect(&buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
            connect(&buttons, &QDialogButtonBox::accepted, &dialog, [&] {
                if (!QJsonDocument::fromJson(editor.toPlainText().toUtf8()).isObject()) {
                    QMessageBox::warning(&dialog, "Automatic layers", "Enter a JSON object, for example {}.");
                    return;
                }
                dialog.accept();
            });
            if (dialog.exec() != QDialog::Accepted) {
                changing = false;
                client.refresh();
                return;
            }
            auto updated = QJsonDocument::fromJson(editor.toPlainText().toUtf8()).object();
            updated["control"] = control.isChecked();
            updated["persist"] = persist.isChecked();
            updated["statistics"] = stats.isChecked();
            if (updated == original) {
                changing = false;
                client.refresh();
                return;
            }
            auto json = QString::fromUtf8(QJsonDocument(updated).toJson(QJsonDocument::Compact));
            submit(action, {"settings", "set", action.command[2], json, "--json"});
        });
    }

    void change(Action action) {
        if (action.command.first() == "settings") {
            preferences(action);
            return;
        }
        auto command = action.command;
        if (command.first() == "runtime") {
            bool ok = false;
            QString value;
            if (command[1] == "term") {
                value = QString::number(QInputDialog::getInt(nullptr, action.label,
                    "Offset in milliseconds (0 resets)", 0, -60000, 60000, 1, &ok));
            } else {
                value = QInputDialog::getText(nullptr, action.label, "Layer name",
                    QLineEdit::Normal, {}, &ok).trimmed();
            }
            if (!ok || value.isEmpty()) return;
            command.insert(3, value);
        } else {
            QMessageBox box(QMessageBox::Question, "Change mapping",
                action.label + "?\n\nThis takes effect immediately and persists across restarts.",
                QMessageBox::Yes | QMessageBox::Cancel);
            box.setTextFormat(Qt::PlainText);
            box.setDefaultButton(QMessageBox::Cancel);
            if (box.exec() != QMessageBox::Yes)
                return;
        }
        submit(action, command);
    }

    void submit(const Action &action, const QStringList &command) {
        if (!current.actions.contains(action)) {
            changing = false;
            QMessageBox::warning(nullptr, "Mapping changed", "Refresh and select the mapping again.");
            client.refresh();
            return;
        }
        changing = true;
        mappings.setEnabled(false);
        client.run(command, [this](auto, QString error) {
            changing = false;
            client.refresh();
            if (!error.isEmpty()) {
                QMessageBox box(QMessageBox::Warning, "Check mapping status",
                                "Refreshing status. Check the current revision before trying again.\n" + error);
                box.setTextFormat(Qt::PlainText);
                box.exec();
            }
        }, 60000);
    }

    void notify() {
        auto text = alerts.update(current.problems, clock.elapsed());
        if (!text.isEmpty())
            icon.showMessage("KMonad Device Manager", text);
    }

    void render(View view) {
        current = view;
        bool offline = view.problems.contains("offline");
        struct Indicator { QString label; QColor color; };
        auto [status, color] = offline ? Indicator{"Unavailable", "#94a3b8"}
            : view.problems.isEmpty() ? Indicator{"Healthy", "#34d399"}
                                      : Indicator{"Needs attention", "#fbbf24"};
        icon.setIcon(keyboard(color));
        QStringList tooltip{QString("KMonad · ") + status};
        if (diagnostics.toPlainText() != view.summary && !diagnostics.textCursor().hasSelection())
            diagnostics.setPlainText(view.summary);
        popup.setHeaderLabels({"KMonad Device Manager", status});
        QSet<QString> expanded;
        for (int i = 0; i < popup.topLevelItemCount(); ++i)
            if (popup.topLevelItem(i)->isExpanded())
                expanded.insert(popup.topLevelItem(i)->text(0));
        popup.clear();
        qDeleteAll(fallback);
        fallback.clear();
        mappings.clear();
        for (auto action : view.actions)
            mappings.addAction(menuText(action.label), this, [this, action] { change(action); });
        mappings.setEnabled(!changing && !view.actions.isEmpty());
        if (view.rows.isEmpty())
            view.rows.append(Row{"No known keyboards", status, view.summary});
        auto first = menu.actions().first();
        for (auto row : view.rows) {
            auto item = new QTreeWidgetItem(&popup, {row.name, row.status});
            auto detail = new QTreeWidgetItem(item, {row.details});
            detail->setFirstColumnSpanned(true);
            item->setExpanded(expanded.contains(row.name));
            auto line = row.name + " · " + row.status;
            tooltip << line;
#ifdef Q_OS_LINUX
            auto label = new QAction(menuText(line), &menu);
            label->setEnabled(false);
            menu.insertAction(first, label);
            fallback << label;
#endif
        }
        icon.setToolTip(tooltip.join("\n"));
        notify();
    }

public:
    Tray() {
        clock.start();
        popup.setWindowFlags(Qt::Popup);
        popup.setColumnCount(2);
        popup.setWordWrap(true);
        popup.setAlternatingRowColors(true);
        popup.setColumnWidth(0, 240);
        popup.setStyleSheet("QTreeView::item { padding: 6px; }");
        connect(&popup, &QTreeWidget::itemClicked, this, [](auto item, int col) {
            if (col || item->childCount())
                item->setExpanded(!item->isExpanded());
        });
        diagnostics.setReadOnly(true);
        connect(&diagnostics, &QPlainTextEdit::selectionChanged, this, [this] {
            if (!diagnostics.textCursor().hasSelection() && diagnostics.toPlainText() != current.summary)
                diagnostics.setPlainText(current.summary);
        });
        diagnostics.setWindowTitle("KMonad diagnostics · Select text to copy");
        diagnostics.resize(550, 400);
        menu.addAction("Show keyboards", this, &Tray::showPopup);
        menu.addAction("Refresh", &client, &Client::refresh);
        menu.addSeparator();
        menu.addMenu(&mappings);
        menu.addAction("Open config folder", this, [this] {
            client.run({"--status", "--json"}, [](QJsonObject data, QString) {
                auto path = data["config_dir"].toString();
                if (!QFileInfo(path).isDir() || !QDesktopServices::openUrl(QUrl::fromLocalFile(path)))
                    QMessageBox::warning(nullptr, "KMonad", "Cannot open the manager’s configuration directory.");
            });
        });
        menu.addAction("Diagnostics…", this, [this] {
            diagnostics.showNormal();
            diagnostics.raise();
            diagnostics.activateWindow();
        });
        menu.addSeparator();
        auto login = menu.addAction("Start at login");
        login->setCheckable(true);
        login->setChecked(atLogin());
        connect(login, &QAction::triggered, this, [login](bool on) {
            if (!setLogin(on)) {
                login->setChecked(atLogin());
                QMessageBox::warning(nullptr, "KMonad", "Cannot change login settings.");
            }
        });
        menu.addAction("Quit tray", qApp, &QCoreApplication::quit);
#ifndef Q_OS_MACOS
        icon.setContextMenu(&menu);
#endif
        connect(&icon, &QSystemTrayIcon::activated, this, [this](auto why) {
            if (why == QSystemTrayIcon::Trigger)
                showPopup();
#ifdef Q_OS_MACOS
            if (why == QSystemTrayIcon::Context)
                menu.popup(QCursor::pos());
#endif
        });
        icon.setIcon(keyboard("#94a3b8"));
        icon.show();
        client.publish = [this](View view) { render(view); };
        client.refresh();
        connect(&tick, &QTimer::timeout, this, &Tray::notify);
        tick.start(500);
    }
};

int main(int argc, char **argv) {
    QApplication app(argc, argv);
    app.setQuitOnLastWindowClosed(false);
    Tray tray;
    return app.exec();
}
