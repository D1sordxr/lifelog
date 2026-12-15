-- Личные активности пользователя (справочник задаётся один раз, дальше отмечается в 1 тап).
CREATE TABLE activities (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    archived_at DATETIME,
    created_at  DATETIME NOT NULL
);

CREATE INDEX activities_user_order ON activities (user_id, sort_order, id);

-- Отметки активностей по дням.
CREATE TABLE day_activities (
    day_id      INTEGER NOT NULL REFERENCES days (id) ON DELETE CASCADE,
    activity_id INTEGER NOT NULL REFERENCES activities (id) ON DELETE CASCADE,
    PRIMARY KEY (day_id, activity_id)
);

CREATE INDEX day_activities_activity ON day_activities (activity_id, day_id);
