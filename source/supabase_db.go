package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SupabaseDB implements the Database interface using direct PostgreSQL connection
type SupabaseDB struct {
	pool *pgxpool.Pool
}

// NewSupabaseDB creates a new Supabase database connection using direct PostgreSQL
func NewSupabaseDB() (*SupabaseDB, error) {
	// For direct connection, we need the database connection string
	// This should be in format: postgresql://postgres:[password]@[host]:[port]/postgres
	dbURL := os.Getenv("SUPABASE_DB_URL")
	
	if dbURL == "" {
		return nil, fmt.Errorf("SUPABASE_DB_URL environment variable is required for direct connection")
	}

	// Create connection pool
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %v", err)
	}

	// Test the connection
	if err := pool.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to ping database: %v", err)
	}

	log.Printf("Successfully connected to Supabase PostgreSQL database")

	return &SupabaseDB{pool: pool}, nil
}

// StoreDeviceToken saves or updates a device token in the database
func (s *SupabaseDB) StoreDeviceToken(registration DeviceRegistration) error {
	// Always use server time for last_updated
	now := time.Now().UTC()

	query := `
		INSERT INTO devices (device_token, app_version, environment, notifications_on, created_date, last_updated, 
			ios_version, device_name, system_name, language, region, time_zone, 
			device_model, device_model_identifier)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (device_token) DO UPDATE SET
			app_version = EXCLUDED.app_version,
			environment = EXCLUDED.environment,
			notifications_on = EXCLUDED.notifications_on,
			last_updated = $6,
			ios_version = EXCLUDED.ios_version,
			device_name = EXCLUDED.device_name,
			system_name = EXCLUDED.system_name,
			language = EXCLUDED.language,
			region = EXCLUDED.region,
			time_zone = EXCLUDED.time_zone,
			device_model = EXCLUDED.device_model,
			device_model_identifier = EXCLUDED.device_model_identifier
		RETURNING (xmax = 0) AS inserted
	`

	var inserted bool
	err := s.pool.QueryRow(context.Background(), query,
		registration.DeviceToken,
		registration.AppVersion,
		registration.Environment,
		registration.NotificationsOn,
		now, // created_date (only set on INSERT)
		now, // last_updated
		registration.IOSVersion,
		registration.DeviceName,
		registration.SystemName,
		registration.Language,
		registration.Region,
		registration.TimeZone,
		registration.DeviceModel,
		registration.DeviceModelIdentifier,
	).Scan(&inserted)

	if err != nil {
		return fmt.Errorf("failed to store device token: %v", err)
	}

	if inserted {
		log.Printf("New device registered: %s", registration.DeviceToken)
	} else {
		log.Printf("Existing device information updated: %s", registration.DeviceToken)
	}

	return nil
}

// GetDeviceToken retrieves a specific device token
func (s *SupabaseDB) GetDeviceToken(token string) (*DeviceRegistration, error) {
	query := `
		SELECT device_token, app_version, environment, notifications_on, created_date, last_updated,
			ios_version, device_name, system_name, language, region, time_zone,
			device_model, device_model_identifier
		FROM devices
		WHERE device_token = $1
	`

	var device DeviceRegistration
	err := s.pool.QueryRow(context.Background(), query, token).Scan(
		&device.DeviceToken,
		&device.AppVersion,
		&device.Environment,
		&device.NotificationsOn,
		&device.CreatedDate,
		&device.LastUpdated,
		&device.IOSVersion,
		&device.DeviceName,
		&device.SystemName,
		&device.Language,
		&device.Region,
		&device.TimeZone,
		&device.DeviceModel,
		&device.DeviceModelIdentifier,
	)

	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query device: %v", err)
	}

	return &device, nil
}

// GetAllDevices returns all registered devices
func (s *SupabaseDB) GetAllDevices() ([]DeviceRegistration, error) {
	query := `
		SELECT device_token, app_version, environment, notifications_on, created_date, last_updated,
			ios_version, device_name, system_name, language, region, time_zone,
			device_model, device_model_identifier
		FROM devices
		ORDER BY created_date DESC
	`

	rows, err := s.pool.Query(context.Background(), query)
	if err != nil {
		return nil, fmt.Errorf("failed to query devices: %v", err)
	}
	defer rows.Close()

	var devices []DeviceRegistration
	for rows.Next() {
		var device DeviceRegistration
		err := rows.Scan(
			&device.DeviceToken,
			&device.AppVersion,
			&device.Environment,
			&device.NotificationsOn,
			&device.CreatedDate,
			&device.LastUpdated,
			&device.IOSVersion,
			&device.DeviceName,
			&device.SystemName,
			&device.Language,
			&device.Region,
			&device.TimeZone,
			&device.DeviceModel,
			&device.DeviceModelIdentifier,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan device row: %v", err)
		}
		devices = append(devices, device)
	}

	return devices, nil
}

// DeleteDeviceToken removes a device token from the database
func (s *SupabaseDB) DeleteDeviceToken(token string) error {
	query := `DELETE FROM devices WHERE device_token = $1`

	_, err := s.pool.Exec(context.Background(), query, token)
	if err != nil {
		return fmt.Errorf("failed to delete device token: %v", err)
	}

	return nil
}



// UpdateSubscriptions updates subscriptions for a device using smart diffing
func (s *SupabaseDB) UpdateSubscriptions(deviceToken string, newSubscriptions []NotificationSubscription) error {
	ctx := context.Background()

	// Start transaction
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	// Get current subscriptions within transaction
	currentSubs, err := s.getSubscriptionsInTx(tx, deviceToken)
	if err != nil {
		return err
	}

	// Calculate what needs to be added and removed
	toAdd, toRemove := calculateSubscriptionDiff(currentSubs, newSubscriptions)

	// Remove obsolete subscriptions
	if len(toRemove) > 0 {
		err = s.removeSubscriptionsInTx(tx, deviceToken, toRemove)
		if err != nil {
			return err
		}
	}

	// Add new subscriptions
	if len(toAdd) > 0 {
		err = s.addSubscriptionsInTx(tx, toAdd)
		if err != nil {
			return err
		}
	}

	// Commit transaction
	err = tx.Commit(ctx)
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %v", err)
	}

	log.Printf("Updated subscriptions for device %s: +%d -%d (total: %d)", 
		deviceToken, len(toAdd), len(toRemove), len(newSubscriptions))

	return nil
}

// subscriptionQuerier is the Query method shared by pgxpool.Pool and pgx.Tx, so the
// subscription SELECT can run either standalone or inside UpdateSubscriptions' transaction.
type subscriptionQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// GetSubscriptions returns all subscriptions for a device (used by the /exists self-heal hash)
func (s *SupabaseDB) GetSubscriptions(deviceToken string) ([]NotificationSubscription, error) {
	return querySubscriptions(s.pool, deviceToken)
}

// Helper function to get subscriptions within a transaction
func (s *SupabaseDB) getSubscriptionsInTx(tx pgx.Tx, deviceToken string) ([]NotificationSubscription, error) {
	return querySubscriptions(tx, deviceToken)
}

func querySubscriptions(q subscriptionQuerier, deviceToken string) ([]NotificationSubscription, error) {
	query := `
		SELECT device_token, entity_id, park_id, timestamp
		FROM notification_subscriptions
		WHERE device_token = $1
		ORDER BY park_id, entity_id
	`

	rows, err := q.Query(context.Background(), query, deviceToken)
	if err != nil {
		return nil, fmt.Errorf("failed to query subscriptions: %v", err)
	}
	defer rows.Close()

	var subscriptions []NotificationSubscription
	for rows.Next() {
		var sub NotificationSubscription
		err := rows.Scan(
			&sub.DeviceToken,
			&sub.EntityID,
			&sub.ParkID,
			&sub.Timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan subscription row: %v", err)
		}
		subscriptions = append(subscriptions, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate subscription rows: %v", err)
	}

	return subscriptions, nil
}

// Helper function to remove subscriptions within a transaction
func (s *SupabaseDB) removeSubscriptionsInTx(tx pgx.Tx, deviceToken string, toRemove []NotificationSubscription) error {
	if len(toRemove) == 0 {
		return nil
	}

	// Build query to remove specific subscriptions
	query := `
		DELETE FROM notification_subscriptions 
		WHERE device_token = $1 AND (park_id, entity_id) IN (
	`
	
	args := []interface{}{deviceToken}
	for i, sub := range toRemove {
		if i > 0 {
			query += ", "
		}
		query += fmt.Sprintf("($%d, $%d)", i*2+2, i*2+3)
		args = append(args, sub.ParkID, sub.EntityID)
	}
	query += ")"

	_, err := tx.Exec(context.Background(), query, args...)
	if err != nil {
		return fmt.Errorf("failed to remove subscriptions: %v", err)
	}

	return nil
}

// Helper function to add subscriptions within a transaction
func (s *SupabaseDB) addSubscriptionsInTx(tx pgx.Tx, toAdd []NotificationSubscription) error {
	if len(toAdd) == 0 {
		return nil
	}

	// Build batch insert query
	query := `
		INSERT INTO notification_subscriptions (device_token, entity_id, park_id, timestamp)
		VALUES 
	`
	
	args := []interface{}{}
	for i, sub := range toAdd {
		if i > 0 {
			query += ", "
		}
		query += fmt.Sprintf("($%d, $%d, $%d, $%d)", i*4+1, i*4+2, i*4+3, i*4+4)
		args = append(args, sub.DeviceToken, sub.EntityID, sub.ParkID, sub.Timestamp)
	}

	_, err := tx.Exec(context.Background(), query, args...)
	if err != nil {
		return fmt.Errorf("failed to add subscriptions: %v", err)
	}

	return nil
}

// calculateSubscriptionDiff determines what subscriptions need to be added and removed
func calculateSubscriptionDiff(current, new []NotificationSubscription) (toAdd, toRemove []NotificationSubscription) {
	// Convert current subscriptions to a set for fast lookup
	currentSet := make(map[string]bool)
	for _, sub := range current {
		key := sub.ParkID + "|" + sub.EntityID
		currentSet[key] = true
	}

	// Convert new subscriptions to a set and track what's new
	newSet := make(map[string]NotificationSubscription)
	for _, sub := range new {
		key := sub.ParkID + "|" + sub.EntityID
		newSet[key] = sub
	}

	// Find additions (in new but not in current)
	for key, sub := range newSet {
		if !currentSet[key] {
			toAdd = append(toAdd, sub)
		}
	}

	// Find removals (in current but not in new)
	for _, sub := range current {
		key := sub.ParkID + "|" + sub.EntityID
		if _, exists := newSet[key]; !exists {
			toRemove = append(toRemove, sub)
		}
	}

	return toAdd, toRemove
}

// GetDevicesSubscribedToEntity returns all devices that are subscribed to a specific entity/park
func (s *SupabaseDB) GetDevicesSubscribedToEntity(entityID, parkID string) ([]DeviceRegistration, error) {
	query := `
		SELECT DISTINCT d.device_token, d.app_version, d.environment, d.notifications_on, d.created_date, d.last_updated,
			d.ios_version, d.device_name, d.system_name, d.language, d.region, d.time_zone,
			d.device_model, d.device_model_identifier
		FROM devices d
		JOIN notification_subscriptions ns ON d.device_token = ns.device_token
		WHERE ns.entity_id = $1 AND ns.park_id = $2 AND d.notifications_on = true
		ORDER BY d.created_date DESC
	`

	rows, err := s.pool.Query(context.Background(), query, entityID, parkID)
	if err != nil {
		return nil, fmt.Errorf("failed to query devices subscribed to entity: %v", err)
	}
	defer rows.Close()

	var devices []DeviceRegistration
	for rows.Next() {
		var device DeviceRegistration
		err := rows.Scan(
			&device.DeviceToken,
			&device.AppVersion,
			&device.Environment,
			&device.NotificationsOn,
			&device.CreatedDate,
			&device.LastUpdated,
			&device.IOSVersion,
			&device.DeviceName,
			&device.SystemName,
			&device.Language,
			&device.Region,
			&device.TimeZone,
			&device.DeviceModel,
			&device.DeviceModelIdentifier,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan device row: %v", err)
		}
		devices = append(devices, device)
	}

	return devices, nil
}



// SetDeviceNotificationState sets the notification state for a device
func (s *SupabaseDB) SetDeviceNotificationState(deviceToken string, notificationsOn bool) error {
	query := `
		UPDATE devices 
		SET notifications_on = $2, last_updated = NOW()
		WHERE device_token = $1
	`

	_, err := s.pool.Exec(context.Background(), query, deviceToken, notificationsOn)
	if err != nil {
		return fmt.Errorf("failed to set notification state: %v", err)
	}

	return nil
}

// StoreUserFeedback saves user feedback to the database
func (s *SupabaseDB) StoreUserFeedback(feedback UserFeedback) error {
	query := `
		INSERT INTO user_feedback (device_token, name, email, feedback, logs, app_version, build_number)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err := s.pool.Exec(context.Background(), query,
		feedback.DeviceToken,
		feedback.Name,
		feedback.Email,
		feedback.Feedback,
		feedback.Logs,
		feedback.AppVersion,
		feedback.BuildNumber,
	)

	if err != nil {
		return fmt.Errorf("failed to store user feedback: %v", err)
	}

	return nil
}

// Close closes the database connection pool
func (s *SupabaseDB) Close() error {
	if s.pool != nil {
		s.pool.Close()
	}
	return nil
}

// ExpireCache is a no-op for direct database implementations
func (s *SupabaseDB) ExpireCache() error {
	// Direct database implementations don't have their own cache
	// This method is only used by the CachedDB wrapper
	return nil
} 

// EntityStatusRecord represents the structure of a record in the entity_status table
type EntityStatusRecord struct {
	EntityID    string    `json:"entity_id"`
	EntityName  string    `json:"entity_name"`
	Status      string    `json:"status"`
	LastUpdated time.Time `json:"last_updated"`
}

// StoreEntityStatus stores or updates the status of an entity in the database
func (s *SupabaseDB) StoreEntityStatus(entityID string, entityName string, status EntityStatus, lastUpdated time.Time) error {
	query := `
		INSERT INTO entity_status (entity_id, entity_name, status, last_updated)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (entity_id) DO UPDATE SET
			entity_name = EXCLUDED.entity_name,
			status = EXCLUDED.status,
			last_updated = EXCLUDED.last_updated
	`
	_, err := s.pool.Exec(context.Background(), query, entityID, entityName, string(status), lastUpdated)
	if err != nil {
		log.Printf("Error storing entity status for entityID %s: %v", entityID, err)
		return fmt.Errorf("failed to store entity status: %w", err)
	}
	return nil
}

// GetEntityStatus retrieves the current status of a single entity from the database
func (s *SupabaseDB) GetEntityStatus(entityID string) (*Entity, error) {
	var record EntityStatusRecord
	query := `
		SELECT entity_id, entity_name, status, last_updated
		FROM entity_status
		WHERE entity_id = $1
	`
	err := s.pool.QueryRow(context.Background(), query, entityID).Scan(
		&record.EntityID,
		&record.EntityName,
		&record.Status,
		&record.LastUpdated,
	)

	if err == pgx.ErrNoRows {
		return nil, nil // Not found is not an error
	}
	if err != nil {
		log.Printf("Error retrieving entity status for entityID %s: %v", entityID, err)
		return nil, fmt.Errorf("failed to retrieve entity status: %w", err)
	}

	return &Entity{
		EntityID:         record.EntityID,
		Name:             record.EntityName,
		Status:           EntityStatus(record.Status),
		LastStatusChange: record.LastUpdated,
	}, nil
}

// GetAllEntityStatuses retrieves the current status of all entities from the database
func (s *SupabaseDB) GetAllEntityStatuses() (map[string]Entity, error) {
	query := `
		SELECT entity_id, entity_name, status, last_updated
		FROM entity_status
	`
	rows, err := s.pool.Query(context.Background(), query)
	if err != nil {
		log.Printf("Error retrieving all entity statuses: %v", err)
		return nil, fmt.Errorf("failed to retrieve all entity statuses: %w", err)
	}
	defer rows.Close()

	entities := make(map[string]Entity)
	for rows.Next() {
		var record EntityStatusRecord
		if err := rows.Scan(&record.EntityID, &record.EntityName, &record.Status, &record.LastUpdated); err != nil {
			log.Printf("Error scanning entity status row: %v", err)
			continue // Or return error, depending on desired behavior
		}
		entities[record.EntityID] = Entity{
			EntityID:         record.EntityID,
			Name:             record.EntityName,
			Status:           EntityStatus(record.Status),
			LastStatusChange: record.LastUpdated,
		}
	}

	return entities, nil
} 