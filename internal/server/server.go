package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type Server struct {
	engine cloud.Engine
	assets fs.FS
	log    *slog.Logger
}

func New(engine cloud.Engine, assets fs.FS, log *slog.Logger, allowedHosts []string, token string) http.Handler {
	s := &Server{engine: engine, assets: assets, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/engine", s.info)
	mux.HandleFunc("GET /api/offer", s.offer)
	mux.HandleFunc("GET /api/machines", s.machines)
	mux.HandleFunc("POST /api/machines", s.create)
	mux.HandleFunc("GET /api/machines/{id}", s.machine)
	mux.HandleFunc("DELETE /api/machines/{id}", s.remove)
	mux.HandleFunc("POST /api/machines/{id}/stop", s.power("stop"))
	mux.HandleFunc("POST /api/machines/{id}/start", s.power("start"))
	mux.HandleFunc("POST /api/machines/{id}/disks", s.addDisk)
	mux.HandleFunc("DELETE /api/machines/{id}/disks/{disk}", s.removeDisk)
	mux.HandleFunc("POST /api/machines/{id}/resize", s.resize)
	mux.HandleFunc("POST /api/machines/{id}/image", s.saveImage)
	mux.HandleFunc("DELETE /api/images/{image}", s.deleteImage)
	mux.HandleFunc("POST /api/images", s.importImage)
	mux.HandleFunc("POST /api/machines/{id}/restore-points", s.saveRestorePoint)
	mux.HandleFunc("POST /api/machines/{id}/restore-points/{rp}/restore", s.restore)
	mux.HandleFunc("DELETE /api/machines/{id}/restore-points/{rp}", s.deleteRestorePoint)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "unknown endpoint", "")
	})
	mux.Handle("/", s.spa())
	return hostCheck(allowedHosts, secureHeaders(sameOrigin(requireToken(token, mux))))
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Info(r.Context()))
}

func (s *Server) offer(w http.ResponseWriter, r *http.Request) {
	o, err := s.engine.Offer(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) machines(w http.ResponseWriter, r *http.Request) {
	scope := r.URL.Query().Get("scope")
	ms, err := s.engine.Machines(r.Context(), scope == "group" || scope == "all")
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}

func (s *Server) machine(w http.ResponseWriter, r *http.Request) {
	m, err := s.engine.Machine(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var spec cloud.Spec
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		writeError(w, http.StatusBadRequest, "The request is not valid JSON for a new machine.", "")
		return
	}
	m, err := s.engine.Create(r.Context(), spec)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("machine created", "id", m.ID, "name", m.Name)
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("machine deleted", "id", r.PathValue("id"))
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) power(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		run := s.engine.Stop
		if action == "start" {
			run = s.engine.Start
		}
		if err := run(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
		s.log.Info("machine "+action, "id", id)
		w.WriteHeader(http.StatusAccepted)
	}
}

func (s *Server) addDisk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SizeGB int `json:"sizeGB"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Send the size of the new disk as sizeGB.", "")
		return
	}
	id := r.PathValue("id")
	if err := s.engine.AddDisk(r.Context(), id, body.SizeGB); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("disk added", "id", id, "sizeGB", body.SizeGB)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) removeDisk(w http.ResponseWriter, r *http.Request) {
	id, disk := r.PathValue("id"), r.PathValue("disk")
	if err := s.engine.RemoveDisk(r.Context(), id, disk); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("disk removed", "id", id, "disk", disk)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) saveImage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Send the image's name as name, or an empty name.", "")
		return
	}
	id := r.PathValue("id")
	if err := s.engine.SaveImage(r.Context(), id, strings.TrimSpace(body.Name)); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("machine saved as image", "id", id)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) importImage(w http.ResponseWriter, r *http.Request) {
	var spec cloud.ImportSpec
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		writeError(w, http.StatusBadRequest, "The request is not valid JSON for an image to import.", "")
		return
	}
	spec.Name, spec.URL, spec.User, spec.Alias, spec.Server = strings.TrimSpace(spec.Name), strings.TrimSpace(spec.URL), strings.TrimSpace(spec.User), strings.TrimSpace(spec.Alias), strings.TrimSpace(spec.Server)
	if err := s.engine.ImportImage(r.Context(), spec); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("image import started", "name", spec.Name)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) deleteImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("image")
	if err := s.engine.DeleteImage(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("image deleted", "image", id)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) resize(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CPU      int `json:"cpu"`
		MemoryMB int `json:"memoryMB"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Send the new size as cpu and memoryMB.", "")
		return
	}
	id := r.PathValue("id")
	if err := s.engine.Resize(r.Context(), id, body.CPU, body.MemoryMB); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("machine resize", "id", id, "cpu", body.CPU, "memoryMB", body.MemoryMB)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) saveRestorePoint(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Send the restore point's name as name, or an empty name.", "")
		return
	}
	id := r.PathValue("id")
	if err := s.engine.SaveRestorePoint(r.Context(), id, strings.TrimSpace(body.Name)); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("restore point saved", "id", id)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	id, rp := r.PathValue("id"), r.PathValue("rp")
	if err := s.engine.Restore(r.Context(), id, rp); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("machine restored", "id", id, "restorePoint", rp)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) deleteRestorePoint(w http.ResponseWriter, r *http.Request) {
	id, rp := r.PathValue("id"), r.PathValue("rp")
	if err := s.engine.DeleteRestorePoint(r.Context(), id, rp); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("restore point deleted", "id", id, "restorePoint", rp)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var verr cloud.ValidationError
	var serr cloud.StateError
	switch {
	case errors.As(err, &serr):
		writeError(w, http.StatusConflict, serr.Message, "")
	case errors.As(err, &verr):
		writeError(w, http.StatusUnprocessableEntity, verr.Message, verr.Field)
	case errors.Is(err, cloud.ErrImageNotFound):
		writeError(w, http.StatusNotFound, "That image doesn't exist (anymore).", "")
	case errors.Is(err, cloud.ErrRestorePointNotFound):
		writeError(w, http.StatusNotFound, "That restore point doesn't exist (anymore).", "")
	case errors.Is(err, cloud.ErrDiskNotFound):
		writeError(w, http.StatusNotFound, "That disk doesn't exist (anymore).", "")
	case errors.Is(err, cloud.ErrNotFound):
		writeError(w, http.StatusNotFound, "That machine doesn't exist (anymore).", "")
	default:
		s.log.Error("engine call failed", "err", err)
		writeError(w, http.StatusBadGateway, s.engine.Info(context.Background()).Name+" returned an error: "+err.Error(), "")
	}
}

func (s *Server) spa() http.Handler {
	files := http.FileServerFS(s.assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if _, err := fs.Stat(s.assets, path); err == nil {
				if strings.HasPrefix(path, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.assets, "index.html")
		if err != nil {
			http.Error(w, "The web UI is not built. Run `make build`, or `make dev` for development.", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

func hostCheck(allowed []string, next http.Handler) http.Handler {
	ok := map[string]bool{}
	for _, h := range allowed {
		ok[strings.ToLower(h)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if !ok[host] {
			http.Error(w, "Lodger only answers on the host it listens on.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; font-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func requireToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			writeError(w, http.StatusUnauthorized, "Open Lodger with the link it printed when it started.", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sameOrigin(next http.Handler) http.Handler {
	protect := http.NewCrossOriginProtection()
	return protect.Handler(next)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message, field string) {
	writeJSON(w, status, map[string]string{"error": message, "field": field})
}
