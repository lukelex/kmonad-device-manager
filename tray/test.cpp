#include "client.h"
#include <QTest>

class TrayTest : public QObject {
    Q_OBJECT
private slots:
    void liveKeyboard() {
        auto data = QJsonDocument::fromJson(R"({
          "devices":[{"id":"d","availability":"connected"}],
          "configurations":[{"id":"cfg","device_id":"d","runtime":{"phase":"running"}}],
          "runtime":{"cfg":{"base":"base","layers":["nav"],"lockedLayers":["nav"],"recording":true,"keyLock":"armed","termOffset":-5}}
        })").object();
        auto view = present(data, true);
        QCOMPARE(view.actions.size(), 5);
        QCOMPARE(view.actions.first().command, QStringList({"settings", "get", "cfg", "--json"}));
        QCOMPARE(view.actions[2].command[1], "lock");
        QCOMPARE(view.actions[3].command[1], "unlock");
        QVERIFY(view.rows.first().status.contains("locked: nav · Key Lock armed · REC"));
        QVERIFY(view.rows.first().details.contains("-5 ms"));
        QVERIFY(present(data, false).actions.isEmpty());
    }
    void nearbyFailures() {
        Alerts alerts;
        QMap<QString,QString> failures{{"a","Desk"}};
        alerts.update(failures, 0);
        failures["b"] = "Laptop";
        alerts.update(failures, 1000);
        QVERIFY(alerts.update(failures, 10000).isEmpty());
        QCOMPARE(alerts.update(failures, 11000), "Desk\nLaptop");
    }
    void connectedBeforeConflicts() {
        auto data = QJsonDocument::fromJson(R"({"devices":[
            {"id":"1","availability":"conflicting"},{"id":"2","availability":"connected"}]})").object();
        QCOMPARE(present(data,true).rows.first().name, "2");
    }
    void resyncAndOutage() {
        qputenv("KMONAD_MANAGER_BIN", QCoreApplication::applicationFilePath().toUtf8());
        Client client;
        QList<View> views;
        client.publish = [&](View view) {
            views.append(view);
            qputenv("TRAY_TEST_OFFLINE", "1");
        };
        client.refresh();
        QTRY_VERIFY_WITH_TIMEOUT(views.size() >= 3, 2500);
        QCOMPARE(views.first().rows.first().status, "Connected, unmapped");
        QVERIFY(views[1].problems.contains("offline"));
        QVERIFY(views[1].actions.isEmpty());
        QCOMPARE(views.last().rows.first().status, "Connected, mapping unknown");
        qunsetenv("TRAY_TEST_OFFLINE");
    }
    void interfaces() {
        auto data = QJsonDocument::fromJson(R"({
          "devices":[{"id":"1","display_name":"Keys","availability":"connected"},
                     {"id":"2","display_name":"Media","availability":"connected"}],
          "parents":[{"name":"Desk","interfaces":[{"keyboards":[{"id":"1"},{"id":"2"}]}]}],
          "configurations":[{"id":"cfg","device_id":"1","name":"Work","runtime":{"phase":"running"}}]
        })").object();
        auto rows = present(data, true).rows;
        QCOMPARE(rows.size(), 1);
        QCOMPARE(rows.first().name, "Desk");
        QVERIFY(rows.first().details.contains("Media"));
        QVERIFY(rows.first().status.contains("Running"));
    }
    void commands() {
        auto data = QJsonDocument::fromJson(R"({
          "event_cursor":{"cursor":"abc"},
          "configurations":[{"id":"cfg_1","name":"Desk","device_id":"scope:all","ownership":"managed","enabled":true,"desired_revision":7},
                            {"id":"cfg_2","ownership":"external","desired_revision":3}]
        })").object();
        auto view = present(data, true);
        QCOMPARE(view.subscribe, QStringList({"events","subscribe","--cursor","abc","--json"}));
        QCOMPARE(view.actions.size(), 1);
        QVERIFY(view.actions.first().label.contains("All keyboards"));
        QCOMPARE(view.actions.first().command, QStringList({"config","disable","cfg_1","7","--json"}));
        QVERIFY(present(data, false).actions.isEmpty());
    }
    void alerts() {
        Alerts alerts;
        QMap<QString,QString> failures{{"a","Desk"},{"b","Laptop"}};
        QVERIFY(alerts.update(failures, 0).isEmpty());
        QVERIFY(alerts.update({}, 9000).isEmpty());
        QVERIFY(alerts.update(failures, 10000).isEmpty());
        QCOMPARE(alerts.update(failures, 20000), "Desk\nLaptop");
        QVERIFY(alerts.update(failures, 21000).isEmpty());
        QCOMPARE(alerts.update({}, 22000), "Recovered: Desk\nRecovered: Laptop");
    }
    void keyboards() {
        auto data = QJsonDocument::fromJson(R"({
          "devices":[{"id":"a","display_name":"Desk","availability":"disconnected"},
                     {"id":"b","display_name":"Laptop","availability":"connected"},
                     {"role":"manager_output","display_name":"Virtual"}],
          "configurations":[{"id":"1","device_id":"b","name":"Work","runtime":{"phase":"running"}},
                            {"id":"2","device_id":"scope:all","name":"Shared","runtime":{"phase":"failed","reason":"Invalid"}}]
        })").object();
        auto view = present(data, true);
        QCOMPARE(view.rows.size(), 3);
        QCOMPARE(view.rows[0].name, "Laptop");
        QCOMPARE(view.rows[0].status, "Running");
        QCOMPARE(view.rows[1].status, "Disconnected");
        QVERIFY(view.rows[2].name.contains("All keyboards"));
        QVERIFY(view.summary.contains("Invalid"));
        QCOMPARE(view.problems.size(), 1);
        auto offline = present(data, false);
        QCOMPARE(offline.rows.size(), 2);
        QVERIFY(offline.rows[0].status.contains("unknown"));
        QVERIFY(offline.actions.isEmpty());
    }
};
int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    auto args = app.arguments().mid(1);
    if (args == QStringList{"snapshot","--json"}) {
        if (qEnvironmentVariableIsSet("TRAY_TEST_OFFLINE"))
            return 1;
        puts(R"({"health":{"healthy":true},"event_cursor":{"cursor":"xyz"},"devices":[{"id":"dev","availability":"connected"}]})");
        return 0;
    }
    if (args == QStringList{"devices","--json"}) {
        puts(R"({"devices":[{"id":"dev","availability":"connected"}]})");
        return 0;
    }
    if (args == QStringList{"events","subscribe","--cursor","xyz","--json"}) {
        puts(R"({"type":"manager.resync_required"})");
        fflush(stdout);
        return app.exec();
    }
    TrayTest test;
    return QTest::qExec(&test, argc, argv);
}
#include "test.moc"
