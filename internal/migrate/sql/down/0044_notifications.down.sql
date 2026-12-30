CREATE TEMP TABLE notification_guard (safe INTEGER CHECK(safe=1));
INSERT INTO notification_guard SELECT NOT EXISTS(SELECT 1 FROM notification_channels)
 AND NOT EXISTS(SELECT 1 FROM notification_events) AND NOT EXISTS(SELECT 1 FROM notification_deliveries);
DROP TABLE notification_guard;
DROP TRIGGER notification_goal;
DROP TRIGGER notification_routine;
DROP TRIGGER notification_proposal;
DROP TRIGGER notification_card;
DROP TRIGGER notification_private_delete;
DROP TRIGGER notification_binding_changed;
DROP TRIGGER notification_authority_changed;
DROP TRIGGER notification_channel_changed;
DROP TRIGGER notification_fanout;
DROP TABLE notification_deliveries;
DROP TABLE notification_events;
DROP TABLE notification_channels;
