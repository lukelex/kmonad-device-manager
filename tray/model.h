#pragma once
#include <QtCore>

class Alerts {
    struct Incident {
        qint64 start;
        QString reported;
    };
    QMap<QString, Incident> incidents;
public:
    QString update(const QMap<QString, QString> &problems, qint64 now) {
        QStringList messages;
        for (auto key : incidents.keys()) {
            if (problems.contains(key))
                continue;
            if (problems.contains("offline") && !incidents[key].reported.isEmpty())
                continue;
            auto previous = incidents.take(key);
            if (!previous.reported.isEmpty())
                messages << "Recovered: " + previous.reported;
        }
        qint64 first = now;
        for (auto key : problems.keys()) {
            if (!incidents.contains(key))
                incidents.insert(key, {now, {}});
            if (incidents[key].reported.isEmpty())
                first = qMin(first, incidents[key].start);
        }
        // Batch failures starting within two seconds, without letting a
        // stream of new failures postpone older notifications indefinitely.
        qint64 last = first;
        for (auto key : problems.keys()) {
            auto incident = incidents[key];
            if (incident.reported.isEmpty() && incident.start <= first + 2000)
                last = qMax(last, incident.start);
        }
        for (auto [key, message] : problems.asKeyValueRange()) {
            auto &incident = incidents[key];
            if (incident.reported.isEmpty() && incident.start <= last && now - last >= 10000) {
                incident.reported = message;
                messages << message;
            }
        }
        return messages.join("\n");
    }
};

struct Row {
    QString name, status, details;
};

struct Action {
    QString label;
    QStringList command;
    bool operator==(const Action &other) const {
        return command == other.command && label == other.label;
    }
};

struct View {
    QStringList subscribe;
    QList<Row> rows;
    QList<Action> actions;
    QMap<QString, QString> problems;
    QString summary;
};

inline QString title(QString text) {
    if (!text.isEmpty())
        text[0] = text[0].toUpper();
    return text;
}

inline QString cursorOf(const QJsonObject &data) {
    return data["event_cursor"].toObject()["cursor"].toString();
}

inline const QString productScope = "scope:product:";

inline View present(QJsonObject data, bool online) {
    View view;
    auto health = data["health"].toObject();
    view.summary = online ? "Manager connected: " + health["reason"].toString()
                          : QString("Manager unavailable");
    if (!online || !health["healthy"].toBool(true))
        view.problems[online ? "manager" : "offline"] = view.summary;
    QMap<QString, QList<QJsonObject>> mappings;
    if (online) {
        auto cursor = cursorOf(data);
        if (!cursor.isEmpty())
            view.subscribe = {"events", "subscribe", "--cursor", cursor, "--json"};
        for (auto value : data["configurations"].toArray()) {
            auto config = value.toObject();
            mappings[config["device_id"].toString()].append(config);
        }
    }
    auto append = [&](Row row, QList<QJsonObject> configs) {
        QStringList phases;
        for (auto config : configs) {
            auto runtime = config["runtime"].toObject();
            auto phase = runtime["phase"].toString();
            auto name = config["name"].toString();
            auto revision = config["desired_revision"].toInteger();
            if (config["ownership"] == "managed" && revision > 0 && config["enabled"].isBool()) {
                QString verb = config["enabled"].toBool() ? "disable" : "enable";
                view.actions.append(Action{title(verb) + " " + name + " · " + row.name,
                    {"config", verb, config["id"].toString(), QString::number(revision), "--json"}});
            }
            auto id = config["id"].toString();
            if (!id.isEmpty() && phase == "running")
                view.actions.append(Action{"Engine preferences… · " + name + " · " + row.name,
                    {"settings", "get", id, "--json"}});
            auto live = data["runtime"].toObject()[id].toObject();
            QString indicator = title(phase);
            if (phase == "running" && runtime["healthy"].toBool(true) && !live.isEmpty()) {
                auto layers = live["layers"].toVariant().toStringList();
                auto locks = live["lockedLayers"].toVariant().toStringList();
                auto base = live["base"].toString();
                indicator += " · " + (layers.isEmpty() ? base : layers.first());
                if (!locks.isEmpty()) indicator += " · locked: " + locks.join(", ");
                if (live["keyLock"].toString("off") != "off") indicator += " · Key Lock " + live["keyLock"].toString();
                if (live["recording"].toBool()) indicator += " · REC";
                row.details += "\nBase: " + base + " · Layers: " + layers.join(", ") +
                    " · Tapping-term offset: " + QString::number(live["termOffset"].toInt()) + " ms";
                auto add = [&](QString label, QString verb) {
                    view.actions.append(Action{label + " · " + name + " · " + row.name,
                        {"runtime", verb, id, "--json"}});
                };
                add("Set base layer…", "base");
                add("Lock layer…", "lock");
                add("Unlock layer…", "unlock");
                add("Set tapping-term offset…", "term");
            }
            phases << indicator;
            QString revisionLabel = revision > 0 ? ", revision " + QString::number(revision) : QString();
            row.details += "\n" + name + " (" + config["ownership"].toString() + revisionLabel + ") · "
                           + phase + ": " + runtime["reason"].toString();
            if (runtime.contains("retry_at"))
                row.details += "\nRetry: " + runtime["retry_at"].toString();
            if (phase == "failed" || phase == "duplicate" || phase == "backoff" ||
                (phase == "running" && !runtime["healthy"].toBool(true)))
                view.problems[config["id"].toString()] = name + ": " + runtime["reason"].toString();
        }
        if (row.status.isEmpty())
            row.status = phases.isEmpty() ? "Connected, unmapped" : phases.join(", ");
        row.details = row.details.trimmed();
        view.summary += "\n\n" + row.name + " · " + row.status + "\n" + row.details;
        view.rows << row;
    };
    struct KeyboardGroup {
        QString name;
        qsizetype position = -1;
    };
    QHash<QString,qsizetype> groups;
    QList<KeyboardGroup> keyboards;
    for (auto parent : data["parents"].toArray()) {
        auto p = parent.toObject();
        for (auto interfaceValue : p["interfaces"].toArray())
            for (auto key : interfaceValue.toObject()["keyboards"].toArray())
                groups[key.toObject()["id"].toString()] = keyboards.size();
        keyboards.append(KeyboardGroup{p["name"].toString()});
    }
    for (int priority : {0, 1, 2}) {
        for (auto item : data["devices"].toArray()) {
            auto d = item.toObject();
            auto id = d["id"].toString();
            auto availability = d["availability"].toString();
            auto order = availability == "connected" ? 0 : availability == "disconnected" ? 2 : 1;
            if (d["role"] == "manager_output" || id.startsWith("scope:") || order != priority)
                continue;
            auto status = title(availability);
            if (!online)
                status += ", mapping unknown";
            else if (availability == "connected" &&
                     (mappings.contains(id) || (!mappings.contains("scope:all") &&
                      !mappings.contains(productScope + d["display_name"].toString()))))
                status.clear();
            append({d["display_name"].toString(id), status, d["reason"].toString()}, mappings.take(id));
            if (groups.contains(id)) {
                auto &group = keyboards[groups[id]];
                if (group.position < 0) {
                    group.position = view.rows.size()-1;
                    continue;
                }
                auto next = view.rows.takeLast();
                auto &row = view.rows[group.position];
                if (row.name != group.name) {
                    row.details.prepend(row.name + ": ");
                    row.name = group.name;
                }
                row.details += "\n" + next.name + " · " + next.status + "\n" + next.details;
                if (row.status != next.status)
                    row.status += ", " + next.status;
            }
        }
    }
    for (auto it = mappings.begin(); it != mappings.end(); ++it) {
        QString name = it.key();
        if (name == "scope:all")
            name = "All keyboards (experimental)";
        else if (name.startsWith(productScope))
            name = "Product: " + name.mid(productScope.size()) + " (experimental)";
        else if (name.isEmpty())
            name = "Unresolved target";
        append({name, {}, {}}, it.value());
    }
    if (online)
        for (auto value : data["diagnostics"].toArray()) {
            auto diag = value.toObject();
            if (diag["severity"] == "error") {
                auto id = diag["resource"].toObject()["id"].toString();
                if (!view.problems.contains(id))
                    view.problems[id] = diag["summary"].toString();
            }
            if (diag["severity"] != "ok")
                view.summary += "\n" + diag["summary"].toString() + " " + diag["remediation"].toString();
        }
    return view;
}
