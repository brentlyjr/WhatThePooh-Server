package main

import (
    "fmt"
	"log"
	"runtime"
	"time"

	"github.com/gofiber/fiber/v2"
    "github.com/google/uuid"
)

// SetupRoutes configures all API routes
func SetupRoutes(app *fiber.App, entityManager *EntityManager, wsClient *WebSocketClient) {
	// Health check
	app.Get("/health", healthHandler)

	// Entity routes
	app.Get("/api/entities", getAllEntitiesHandler(entityManager))
	app.Get("/api/entities/:id", getEntityByIDHandler(entityManager))

	// Device routes
	app.Post("/api/register-device", registerDeviceHandler)
	app.Get("/api/devices", getAllDevicesHandler)
	app.Get("/api/devices/:token/exists", checkDeviceExistsHandler)
	app.Delete("/api/devices/:token", deleteDeviceHandler)
	app.Post("/api/enable-notifications", enableNotificationsHandler)

	// Subscription routes
	app.Post("/api/update-ride-subscriptions", updateRideSubscriptionsHandler)
	app.Post("/api/disable-subscriptions", disableSubscriptionsHandler)

	// Cache management
	app.Post("/api/cache/expire", expireCacheHandler)

	// User feedback
	app.Post("/api/feedback", feedbackHandler)

	// Metrics
	app.Get("/api/metrics", metricsHandler(entityManager, wsClient))

    // APNS send route
    app.Post("/api/notifications/send", sendAPNSNotificationHandler)
}

// healthHandler handles health check requests
func healthHandler(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status": "healthy",
	})
}

// getAllEntitiesHandler returns all entities
func getAllEntitiesHandler(entityManager *EntityManager) fiber.Handler {
	return func(c *fiber.Ctx) error {
		entities := entityManager.GetAllEntities()
		return c.JSON(entities)
	}
}

// getEntityByIDHandler returns a specific entity
func getEntityByIDHandler(entityManager *EntityManager) fiber.Handler {
	return func(c *fiber.Ctx) error {
		entityID := c.Params("id")
		entity, exists := entityManager.GetEntity(entityID)
		if !exists {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "Entity not found",
			})
		}
		return c.JSON(entity)
	}
}

// registerDeviceHandler handles device registration with optional subscriptions
func registerDeviceHandler(c *fiber.Ctx) error {
	var req struct {
		DeviceRegistration
		Subscriptions []NotificationSubscription `json:"subscriptions,omitempty"`
	}
	
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	// Set default environment if not provided
	if req.Environment == "" {
		req.Environment = "development"
	}

	log.Printf("Received device registration: DeviceToken=%s, AppVersion=%s, Environment=%s, NotificationsOn=%t, Subscriptions=%d, LastUpdated=%v",
		req.DeviceToken, req.AppVersion, req.Environment, req.NotificationsOn, len(req.Subscriptions), req.LastUpdated)

	if req.DeviceToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Device token is required",
		})
	}

	// Validate environment
	if req.Environment != "development" && req.Environment != "production" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Environment must be 'development' or 'production'",
		})
	}

	// Store the device (this will automatically re-enable notifications if the device was previously disabled)
	if err := db.StoreDeviceToken(req.DeviceRegistration); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	// Process subscriptions (empty array means unsubscribe from all)
	if len(req.Subscriptions) == 0 {
		log.Printf("Device %s is registering with no subscriptions (unsubscribe from all)", req.DeviceToken)
	}
	
	now := time.Now().UTC()
	for i := range req.Subscriptions {
		req.Subscriptions[i].DeviceToken = req.DeviceToken
		req.Subscriptions[i].Timestamp = now
	}
	
	if err := db.UpdateSubscriptions(req.DeviceToken, req.Subscriptions); err != nil {
		log.Printf("Failed to set subscriptions for device %s: %v", req.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Device registered but failed to set subscriptions",
		})
	}

	return c.JSON(fiber.Map{
		"status": "Device registered successfully",
		"subscriptionsCount": len(req.Subscriptions),
	})
}

// disableSubscriptionsHandler disables notifications for a device
func disableSubscriptionsHandler(c *fiber.Ctx) error {
	var req struct {
		DeviceToken   string                    `json:"deviceToken"`
		Subscriptions []NotificationSubscription `json:"subscriptions"`
	}
	
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	if req.DeviceToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "deviceToken is required",
		})
	}

	// Check if device exists
	device, err := db.GetDeviceToken(req.DeviceToken)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to verify device",
		})
	}

	if device == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Device not found",
		})
	}

	// Disable notifications
	if err := db.SetDeviceNotificationState(req.DeviceToken, false); err != nil {
		log.Printf("Failed to disable notifications for device %s: %v", req.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to disable notifications",
		})
	}

	// Update subscriptions to current state (even if empty array)
	now := time.Now().UTC()
	for i := range req.Subscriptions {
		req.Subscriptions[i].DeviceToken = req.DeviceToken
		req.Subscriptions[i].Timestamp = now
	}
	
	if err := db.UpdateSubscriptions(req.DeviceToken, req.Subscriptions); err != nil {
		log.Printf("Failed to update subscriptions for device %s: %v", req.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to update subscriptions",
		})
	}

	log.Printf("Disabled notifications for device %s with %d subscriptions", req.DeviceToken, len(req.Subscriptions))

	return c.JSON(fiber.Map{
		"status": "Notifications disabled successfully",
		"deviceToken": req.DeviceToken,
		"subscriptionsCount": len(req.Subscriptions),
	})
}

// getAllDevicesHandler returns all registered devices
func getAllDevicesHandler(c *fiber.Ctx) error {
	devices, err := db.GetAllDevices()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	return c.JSON(devices)
}

// checkDeviceExistsHandler checks if a device exists
func checkDeviceExistsHandler(c *fiber.Ctx) error {
	token := c.Params("token")
	device, err := db.GetDeviceToken(token)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	if device == nil {
		return c.JSON(fiber.Map{
			"exists": false,
		})
	}

	deviceInfo := fiber.Map{
		"notificationsOn": device.NotificationsOn,
	}

	// Subscription fingerprint lets the client detect a drifted subscription set (e.g. an update
	// lost when the app was killed) and re-sync. Optional: on a lookup failure we omit it rather
	// than failing the whole check, and the client falls back to the notificationsOn compare.
	if subscriptions, err := db.GetSubscriptions(token); err != nil {
		log.Printf("Failed to load subscriptions for device %s exists check: %v", token, err)
	} else {
		deviceInfo["subscriptionsHash"] = subscriptionsHash(subscriptions)
		deviceInfo["subscriptionCount"] = len(subscriptions)
	}

	return c.JSON(fiber.Map{
		"exists": true,
		"device": deviceInfo,
	})
}

// deleteDeviceHandler deletes a device
func deleteDeviceHandler(c *fiber.Ctx) error {
	token := c.Params("token")
	
	// Check if device exists before attempting deletion
	device, err := db.GetDeviceToken(token)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error checking device existence",
		})
	}
	
	if device == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "No device found with that token",
		})
	}
	
	// Attempt deletion
	if err := db.DeleteDeviceToken(token); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	
	return c.JSON(fiber.Map{
		"status": "Device deleted successfully",
	})
}

// enableNotificationsHandler enables notifications for a device
func enableNotificationsHandler(c *fiber.Ctx) error {
	var req struct {
		DeviceToken   string                    `json:"deviceToken"`
		Subscriptions []NotificationSubscription `json:"subscriptions"`
	}
	
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	if req.DeviceToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "deviceToken is required",
		})
	}
	
	// Check if device exists
	device, err := db.GetDeviceToken(req.DeviceToken)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error checking device existence",
		})
	}
	
	if device == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "No device found with that token",
		})
	}
	
	// Enable notifications
	if err := db.SetDeviceNotificationState(req.DeviceToken, true); err != nil {
		log.Printf("Failed to enable notifications for device %s: %v", req.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to enable notifications",
		})
	}

	// Update subscriptions to current state
	now := time.Now().UTC()
	for i := range req.Subscriptions {
		req.Subscriptions[i].DeviceToken = req.DeviceToken
		req.Subscriptions[i].Timestamp = now
	}
	
	if err := db.UpdateSubscriptions(req.DeviceToken, req.Subscriptions); err != nil {
		log.Printf("Failed to update subscriptions for device %s: %v", req.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to update subscriptions",
		})
	}

	log.Printf("Enabled notifications for device %s with %d subscriptions", req.DeviceToken, len(req.Subscriptions))
	
	return c.JSON(fiber.Map{
		"status": "Notifications enabled successfully",
		"deviceToken": req.DeviceToken,
		"subscriptionsCount": len(req.Subscriptions),
	})
}


// metricsHandler returns server metrics
func metricsHandler(entityManager *EntityManager, wsClient *WebSocketClient) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Get device count
		devices, err := db.GetAllDevices()
		deviceCount := 0
		if err != nil {
			log.Printf("Error getting device count for metrics: %v", err)
		} else {
			deviceCount = len(devices)
		}

		// Get entity statistics
		entityStats := map[string]interface{}{
			"total_entities": len(entityManager.GetAllEntities()),
			"statuses":      make(map[string]int),
		}
		
		// Calculate entity statistics
		entities := entityManager.GetAllEntities()
		for _, entity := range entities {
			// Count by status
			status := string(entity.Status)
			entityStats["statuses"].(map[string]int)[status]++
		}

		bootstrapComplete, bootstrapDuration := wsClient.GetBootstrapStats()

		return c.JSON(fiber.Map{
			"queue_length":   len(EntityQueue),
			"queue_drops":    entityQueueDrops.Load(),
			"entity_count":   len(entityManager.GetAllEntities()),
			"entity_stats":   entityStats,
			"device_count":   deviceCount,
			"goroutines":     runtime.NumGoroutine(),
			"restarts":       GetReconnectionTimestamps(),
			"events":         wsClient.GetEventStats(),
			"statuses":       wsClient.GetStatusStats(),
			"seq_gaps":       wsClient.GetSeqGaps(),
			"resyncs":        wsClient.GetResyncs(),
			"bootstrap_complete":    bootstrapComplete,
			"bootstrap_duration_ms": bootstrapDuration.Milliseconds(),
			"heartbeat_interval_ms": wsClient.GetHeartbeatInterval().Milliseconds(),
			"status_alerts_hourly":  statusAlertsHourly(),

			"server_start":   serverStartTime,
		})
	}
}

// sendAPNSNotificationHandler sends a full APNS notification to a specific device token
func sendAPNSNotificationHandler(c *fiber.Ctx) error {
    var req NotificationRequest
    if err := c.BodyParser(&req); err != nil {
        return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
            "error": "Invalid request body",
        })
    }

    if req.DeviceToken == "" {
        return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
            "error": "deviceToken is required",
        })
    }

    // Validate token format
    if !ValidateDeviceToken(req.DeviceToken) {
        return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
            "error": "invalid device token format",
        })
    }

    // Default environment: from DB if present, else development
    if req.Environment == "" {
        if device, err := db.GetDeviceToken(req.DeviceToken); err == nil && device != nil && device.Environment != "" {
            req.Environment = device.Environment
        } else {
            req.Environment = "development"
        }
    }

    // Validate environment value if provided
    if req.Environment != "development" && req.Environment != "production" {
        return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
            "error": "environment must be 'development' or 'production'",
        })
    }

    // Ensure timestamp
    if req.Timestamp.IsZero() {
        req.Timestamp = time.Now().UTC()
    }

    // Provide sensible defaults for title/message if not supplied
    if req.Title == "" {
        if req.ParkID != "" {
            req.Title = getParkName(req.ParkID)
        } else {
            req.Title = "Notification"
        }
    }
    if req.Message == "" {
        if req.EntityName != "" && req.NewStatus != "" {
            req.Message = fmt.Sprintf("%s is now %s", req.EntityName, req.NewStatus)
        } else {
            req.Message = "Test notification"
        }
    }

    // Ensure a notification ID so we can echo it back
    if req.NotificationID == "" {
        req.NotificationID = uuid.New().String()
    }

    if err := SendPushNotification(req); err != nil {
        return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
            "error":   "Failed to send APNS notification",
            "details": err.Error(),
        })
    }

    return c.JSON(fiber.Map{
        "status":          "sent",
        "deviceToken":     req.DeviceToken,
        "environment":     req.Environment,
        "notificationId":  req.NotificationID,
        "title":           req.Title,
        "message":         req.Message,
        "entityId":        req.EntityID,
        "entityName":      req.EntityName,
        "parkId":          req.ParkID,
        "oldStatus":       req.OldStatus,
        "newStatus":       req.NewStatus,
        "oldWaitTime":     req.OldWaitTime,
        "newWaitTime":     req.NewWaitTime,
        "timestamp":       req.Timestamp,
    })
}

// updateRideSubscriptionsHandler handles updating ride subscriptions for a device
func updateRideSubscriptionsHandler(c *fiber.Ctx) error {
	var updateData RideSubscriptionUpdate
	if err := c.BodyParser(&updateData); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	// Validate required fields
	if updateData.DeviceToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Device token is required",
		})
	}

	if len(updateData.Subscriptions) == 0 {
		// Empty subscriptions array is valid - means unsubscribe from everything
		log.Printf("Device %s is unsubscribing from all notifications", updateData.DeviceToken)
	}

	// Verify device exists
	device, err := db.GetDeviceToken(updateData.DeviceToken)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to verify device token",
		})
	}
	if device == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Device token not found. Please register device first.",
		})
	}

	// Set timestamps for all subscriptions
	now := time.Now().UTC()
	for i := range updateData.Subscriptions {
		updateData.Subscriptions[i].DeviceToken = updateData.DeviceToken
		updateData.Subscriptions[i].Timestamp = now
	}

	// Update subscriptions using smart diffing
	if err := db.UpdateSubscriptions(updateData.DeviceToken, updateData.Subscriptions); err != nil {
		log.Printf("Failed to update subscriptions for device %s: %v", updateData.DeviceToken, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to update subscriptions",
		})
	}

	// Log successful update
	totalSubscriptions := len(updateData.Subscriptions)
	log.Printf("Successfully updated subscriptions for device %s: %d total subscriptions", 
		updateData.DeviceToken, totalSubscriptions)

	return c.JSON(fiber.Map{
		"status": "Subscriptions updated successfully",
		"totalSubscriptions": totalSubscriptions,
		"timestamp": now,
	})
}

// feedbackHandler handles user feedback submissions
func feedbackHandler(c *fiber.Ctx) error {
	var req UserFeedback
	
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	// Validate device token format if provided (lenient validation for feedback)
	if req.DeviceToken != nil && *req.DeviceToken != "" {
		// Log the device token for debugging (remove this after testing)
		log.Printf("Feedback device token: %s (length: %d)", *req.DeviceToken, len(*req.DeviceToken))
		
		// For feedback, we allow any non-empty string as device token
		// This accommodates simulator tokens and other formats
		if len(*req.DeviceToken) < 10 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "Device token must be at least 10 characters",
			})
		}
	}

	// Validate feedback length if provided (but not required)
	if req.Feedback != nil && *req.Feedback != "" && len(*req.Feedback) > 1000 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Feedback must be 1000 characters or less",
		})
	}

	// Validate name length if provided
	if req.Name != nil && len(*req.Name) > 255 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Name must be 255 characters or less",
		})
	}

	// Validate email length if provided (no format validation)
	if req.Email != nil && len(*req.Email) > 255 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Email must be 255 characters or less",
		})
	}

	// Validate app version / build number length if provided
	if req.AppVersion != nil && len(*req.AppVersion) > 64 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "App version must be 64 characters or less",
		})
	}
	if req.BuildNumber != nil && len(*req.BuildNumber) > 64 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Build number must be 64 characters or less",
		})
	}

	// Validate logs length if provided (allow larger logs for debugging)
	if req.Logs != nil && len(*req.Logs) > 20*1024*1024 { // 20MB limit
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Logs must be 20MB or less",
		})
	}

	// Store the feedback (even if all fields are empty)
	if err := db.StoreUserFeedback(req); err != nil {
		log.Printf("Failed to store user feedback: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to store feedback",
		})
	}

	log.Printf("User feedback stored successfully")
	return c.JSON(fiber.Map{
		"status": "Feedback submitted successfully",
		"timestamp": time.Now().UTC(),
	})
}

// expireCacheHandler expires the cache by clearing all cached data and reloading from database
func expireCacheHandler(c *fiber.Ctx) error {
	log.Printf("Cache expiration requested")
	
	if err := db.ExpireCache(); err != nil {
		log.Printf("Failed to expire cache: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to expire cache",
			"details": err.Error(),
		})
	}
	
	log.Printf("Cache expired successfully")
	return c.JSON(fiber.Map{
		"status": "Cache expired successfully",
		"timestamp": time.Now().UTC(),
	})
}