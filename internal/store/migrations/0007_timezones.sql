-- Часовой пояс пользователя (пусто = пояс сервера) и часовой пояс конкретного дня
-- (фиксируется при подъёме, чтобы перелёты не сдвигали прошлые дни).
ALTER TABLE users ADD COLUMN tz TEXT NOT NULL DEFAULT '';
ALTER TABLE days ADD COLUMN tz TEXT NOT NULL DEFAULT '';
