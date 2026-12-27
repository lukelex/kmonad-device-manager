#pragma once
#include <QtCore>

class Alerts {
    QMap<QString, qint64> started;
    QMap<QString, QString> sent;
public:
    QString update(const QMap<QString, QString> &problems, qint64 now) {
        QStringList messages;
        for (auto key : started.keys()) {
            if (problems.contains(key) || problems.contains("offline"))
                continue;
            started.remove(key);
            if (sent.contains(key))
                messages << "Recovered: " + sent.take(key);
        }
        for (auto [key, message] : problems.asKeyValueRange()) {
            if (!started.contains(key))
                started[key] = now;
            if (!sent.contains(key) && now - started[key] >= 10000) {
                sent[key] = message;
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

inline View present(QJsonObject data, bool online) {
    View view;
    auto health = data["health"].toObject();
    view.summary = online ? "Manager connected: " + health["reason"].toString()
                          : QString("Manager unavailable");
    if (!online || !health["healthy"].toBool(true))
        view.problems[online ? "manager" : "offline"] = view.summary;
    QMap<QString, QList<QJsonObject>> mappings;
    if (online) {
        auto cursor = data["event_cursor"].toObject()["cursor"].toString();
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
            phases << title(phase);
            row.details += "\n" + name + " (" + config["ownership"].toString() + ") · "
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
    QHash<QString,int> groups;
    QStringList names;
    for (auto parent : data["parents"].toArray()) {
        auto p = parent.toObject();
        for (auto interfaceValue : p["interfaces"].toArray())
            for (auto key : interfaceValue.toObject()["keyboards"].toArray())
                groups[key.toObject()["id"].toString()] = names.size();
        names << p["name"].toString();
    }
    QMap<int,int> positions;
    for (bool disconnected : {false, true}) {
        for (auto item : data["devices"].toArray()) {
            auto d = item.toObject();
            auto id = d["id"].toString();
            auto availability = d["availability"].toString();
            if (d["role"] == "manager_output" || id.startsWith("scope:") ||
                (availability == "disconnected") != disconnected)
                continue;
            auto status = title(availability);
            if (!online)
                status += ", mapping unknown";
            else if (availability == "connected" &&
                     (mappings.contains(id) || (!mappings.contains("scope:all") &&
                      !mappings.contains("scope:product:" + d["product"].toString()))))
                status.clear();
            append({d["display_name"].toString(id), status, d["reason"].toString()}, mappings.take(id));
            if (groups.contains(id)) {
                int group = groups[id];
                if (!positions.contains(group)) {
                    positions[group] = view.rows.size()-1;
                    continue;
                }
                auto next = view.rows.takeLast();
                auto &row = view.rows[positions[group]];
                if (row.name != names[group]) {
                    row.details.prepend(row.name + ": ");
                    row.name = names[group];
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
        else if (name.startsWith("scope:product:"))
            name = "Product: " + name.mid(14) + " (experimental)";
        else if (name.isEmpty())
            name = "Unresolved target";
        append({name, {}, {}}, it.value());
    }
    if (online)
        for (auto value : data["diagnostics"].toArray()) {
            auto diag = value.toObject();
            if (diag["severity"] != "ok")
                view.summary += "\n" + diag["summary"].toString() + " " + diag["remediation"].toString();
        }
    return view;
}
