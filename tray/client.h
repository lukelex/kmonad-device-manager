#pragma once
#include "platform.h"
#include "model.h"

// Only a snapshot may authorize actions. Subscribe from its cursor, then
// replace the entire view on any event (including a resync request).
class Client : public QObject {
    QProcess events;
    QTimer retry;
    bool reading = false, pending = false, unavailable = false;
    using Reply = std::function<void(QJsonObject, QString)>;

    void inventory(QJsonObject data, bool online, QString error) {
        auto render = [this, data, online, error](QJsonObject tree, QString) mutable {
            data["parents"] = tree.value("parents");
            auto view = present(data, online);
            if (!error.isEmpty())
                view.summary += "\n" + error;
            publish(view);
            if (online)
                events.start(managerPath(), view.subscribe);
            finish(online ? 30000 : 3000);
        };
        if (data["devices"].toArray().size() > 1)
            run({"devices", "--tree", "--json"}, render);
        else
            render({}, {});
    }

    void readSnapshot() {
        reading = true;
        run({"snapshot", "--json"}, [this](auto data, QString error) {
            if (!error.isEmpty() || cursorOf(data).isEmpty()
                || !data["health"].isObject()) {
                if (!unavailable)
                    publish(present({}, false));
                unavailable = true;
                run({"devices", "--json"}, [this, error](auto devices, QString problem) {
                    inventory(devices, false, error + "\n" + problem);
                });
                return;
            }
            unavailable = false;
            inventory(data, true, {});
        });
    }

    void finish(int delay) {
        reading = false;
        retry.start(pending ? 100 : delay);
        pending = false;
    }

public:
    std::function<void(View)> publish;

    Client() {
        retry.setSingleShot(true);
        connect(&retry, &QTimer::timeout, this, &Client::refresh);
        connect(&events, &QProcess::readyReadStandardOutput, this, [this] {
            events.readAllStandardOutput();
            events.kill();
        });
        connect(&events, &QProcess::finished, this, [this] { retry.start(150); });
        connect(&events, &QProcess::errorOccurred, this, [this](auto e) {
            if (e == QProcess::FailedToStart)
                retry.start(3000);
        });
    }

    ~Client() {
        events.disconnect(this);
        events.kill();
        events.waitForFinished(1000);
    }

    void refresh() {
        if (reading)
            pending = true;
        else if (events.state() != QProcess::NotRunning)
            events.kill();
        else
            readSnapshot();
    }

    void run(QStringList args, Reply reply, int timeoutMs = 5000) {
        auto path = managerPath();
        if (path.isEmpty()) {
            reply({}, "Cannot find kmonad-device-manager");
            return;
        }
        auto p = new QProcess(this);
        auto done = [p, reply](bool ok) {
            p->deleteLater();
            auto bytes = p->readAllStandardOutput();
            auto data = QJsonDocument::fromJson(bytes).object();
            QString error;
            if (!ok || data.isEmpty()) {
                auto detail = p->readAllStandardError();
                error = QString::fromUtf8(detail.isEmpty() ? bytes : detail).left(800);
                if (error.isEmpty())
                    error = p->errorString();
            }
            reply(data, error);
        };
        connect(p, &QProcess::finished, this, [done](int code, auto status) {
            done(code == 0 && status == QProcess::NormalExit);
        });
        connect(p, &QProcess::errorOccurred, this, [done](auto e) {
            if (e == QProcess::FailedToStart)
                done(false);
        });
        QTimer::singleShot(timeoutMs, p, &QProcess::kill);
        p->start(path, args);
    }
};
