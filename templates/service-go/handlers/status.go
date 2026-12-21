package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Removel/Icarus/sdk/go/service"
)

func Register(app *service.Service) error {
	return app.HandleUser("GET /api/status", Status)
}

func Status(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "running"})
}
