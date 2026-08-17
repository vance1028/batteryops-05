package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"batteryops/internal/domain"
	"batteryops/internal/service"
)

// Server wires the service to HTTP endpoints.
type Server struct {
	svc  *service.Service
	mux  *http.ServeMux
	idem *idempotencyCache
}

// New constructs the server and registers routes.
func New(svc *service.Service) *Server {
	s := &Server{
		svc:  svc,
		mux:  http.NewServeMux(),
		idem: newIdempotencyCache(),
	}
	s.routes()
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.health)

	s.mux.HandleFunc("GET /api/cabins", s.listCabins)
	s.mux.HandleFunc("GET /api/parts", s.listParts)
	s.mux.HandleFunc("POST /api/parts/{sku}/restock", s.restock)
	s.mux.HandleFunc("GET /api/violations", s.listViolations)

	s.mux.HandleFunc("POST /api/inspections", s.idempotent(s.createInspection))
	s.mux.HandleFunc("GET /api/inspections", s.listInspections)
	s.mux.HandleFunc("GET /api/inspections/{id}", s.getInspection)
	s.mux.HandleFunc("POST /api/inspections/claim", s.claimInspection)
	s.mux.HandleFunc("POST /api/inspections/{id}/start", s.startInspection)
	s.mux.HandleFunc("POST /api/inspections/{id}/readings", s.submitReading)
	s.mux.HandleFunc("POST /api/inspections/{id}/report", s.idempotent(s.reportAbnormal))
	s.mux.HandleFunc("POST /api/inspections/{id}/complete", s.completeInspection)

	s.mux.HandleFunc("GET /api/workorders", s.listWorkOrders)
	s.mux.HandleFunc("GET /api/workorders/{id}", s.getWorkOrder)
	s.mux.HandleFunc("POST /api/workorders/{id}/dispatch", s.idempotent(s.dispatchWorkOrder))
	s.mux.HandleFunc("POST /api/workorders/{id}/accept", s.acceptWorkOrder)
	s.mux.HandleFunc("POST /api/workorders/{id}/assign", s.assignEngineer)
	s.mux.HandleFunc("POST /api/workorders/{id}/parts", s.requisitionParts)
	s.mux.HandleFunc("POST /api/workorders/{id}/complete", s.completeWorkOrder)

	s.mux.HandleFunc("GET /api/gridops", s.listGridOps)
	s.mux.HandleFunc("POST /api/gridops", s.idempotent(s.initiateGridOp))
	s.mux.HandleFunc("POST /api/gridops/{id}/confirm", s.confirmGridOp)
	s.mux.HandleFunc("POST /api/gridops/{id}/execute", s.executeGridOp)
	s.mux.HandleFunc("POST /api/gridops/{id}/abort", s.abortGridOp)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorResponse struct {
	Error string `json:"error"`
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), errorResponse{Error: err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrAlreadyClaimed), errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrVersionMismatch):
		return http.StatusConflict
	case errors.Is(err, domain.ErrInsufficientStock):
		return http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrInvalidState), errors.Is(err, domain.ErrDoubleConfirm), errors.Is(err, domain.ErrUnknownSKU):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrUnassigned):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// --- cabin / parts / violations ---

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) listCabins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListCabins())
}

func (s *Server) listParts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListParts())
}

func (s *Server) listViolations(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListViolations())
}

func (s *Server) restock(w http.ResponseWriter, r *http.Request) {
	sku := r.PathValue("sku")
	var req struct {
		Qty int `json:"qty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	s.svc.Restock(sku, req.Qty)
	writeJSON(w, http.StatusOK, s.svc.ListParts())
}

// --- inspections ---

func (s *Server) createInspection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CabinID string `json:"cabin_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	t, err := s.svc.CreateInspection(req.CabinID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) listInspections(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListTasks())
}

func (s *Server) getInspection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, ok := s.svc.GetTask(id)
	if !ok {
		writeError(w, domain.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) claimInspection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CabinID     string `json:"cabin_id"`
		InspectorID string `json:"inspector_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	t, err := s.svc.ClaimOrReassign(req.CabinID, req.InspectorID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) startInspection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := s.svc.StartInspection(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) submitReading(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Temperature float64 `json:"temperature"`
		Voltage     float64 `json:"voltage"`
		SOC         float64 `json:"soc"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	t, err := s.svc.SubmitReading(id, domain.Reading{
		Temperature: req.Temperature,
		Voltage:     req.Voltage,
		SOC:         req.SOC,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) reportAbnormal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Description string `json:"description"`
		BlackStart  bool   `json:"black_start"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	wo, _, err := s.svc.ReportAbnormal(id, req.Description, req.BlackStart)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wo)
}

func (s *Server) completeInspection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := s.svc.CompleteInspection(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// --- work orders ---

func (s *Server) listWorkOrders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListWorkOrders())
}

func (s *Server) getWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wo, ok := s.svc.GetWorkOrder(id)
	if !ok {
		writeError(w, domain.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) dispatchWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		LeaderID string `json:"leader_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	wo, err := s.svc.DispatchWorkOrder(r.Context(), id, req.LeaderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) acceptWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		LeaderID string `json:"leader_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	wo, err := s.svc.AcceptWorkOrder(id, req.LeaderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) assignEngineer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		EngineerID string `json:"engineer_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	wo, err := s.svc.AssignEngineer(id, req.EngineerID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) requisitionParts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Parts []domain.PartUsage `json:"parts"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	wo, err := s.svc.RequisitionParts(id, req.Parts)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) completeWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wo, _, err := s.svc.CompleteWorkOrder(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

// --- grid operations ---

func (s *Server) listGridOps(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.ListGridOps())
}

func (s *Server) initiateGridOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type        string `json:"type"`
		CabinID     string `json:"cabin_id"`
		InitiatedBy string `json:"initiated_by"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	g, err := s.svc.InitiateGridOp(domain.GridOpType(req.Type), req.CabinID, req.InitiatedBy)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) confirmGridOp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Role        string `json:"role"`
		ConfirmerID string `json:"confirmer_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	g, err := s.svc.ConfirmGridOp(id, domain.ConfirmRole(req.Role), req.ConfirmerID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) executeGridOp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.svc.ExecuteGridOp(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) abortGridOp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.svc.AbortGridOp(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// --- idempotency ---

type cachedResponse struct {
	status int
	body   []byte
	hdr    http.Header
}

type idempotencyCache struct {
	mu   sync.Mutex
	data map[string]cachedResponse
}

func newIdempotencyCache() *idempotencyCache {
	return &idempotencyCache{data: make(map[string]cachedResponse)}
}

func (c *idempotencyCache) get(key string) (cachedResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.data[key]
	return v, ok
}

func (c *idempotencyCache) set(key string, v cachedResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] = v
}

// idempotent caches the handler response keyed by the Idempotency-Key header
// scoped to method and path, so a retried request returns the original result.
func (s *Server) idempotent(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			h(w, r)
			return
		}
		cacheKey := r.Method + ":" + r.URL.Path + ":" + key
		if v, ok := s.idem.get(cacheKey); ok {
			for k, vs := range v.hdr {
				for _, val := range vs {
					w.Header().Add(k, val)
				}
			}
			w.WriteHeader(v.status)
			_, _ = w.Write(v.body)
			return
		}
		rec := getRecorder()
		defer recorderPool.Put(rec)
		h(rec, r)
		rec.flush(w)
		s.idem.set(cacheKey, cachedResponse{status: rec.status, body: rec.buf.Bytes(), hdr: rec.header.Clone()})
	}
}

// recorderPool keeps recorders between requests so that recording an idempotent
// response does not have to allocate one every time.
var recorderPool = sync.Pool{}

// getRecorder takes a recorder from the pool and clears it for this request.
func getRecorder() *recorder {
	rec := recorderPool.Get().(*recorder)
	rec.header = make(http.Header)
	rec.status = 0
	rec.wrote = false
	rec.buf.Reset()
	return rec
}

// recorder captures a handler's response so it can be replayed for idempotency.
type recorder struct {
	header http.Header
	status int
	wrote  bool
	buf    bytes.Buffer
}

func (r *recorder) Header() http.Header {
	return r.header
}

func (r *recorder) WriteHeader(code int) {
	if r.wrote {
		return
	}
	r.status = code
	r.wrote = true
}

func (r *recorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.status = http.StatusOK
		r.wrote = true
	}
	return r.buf.Write(b)
}

func (r *recorder) flush(w http.ResponseWriter) {
	for k, vs := range r.header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	if r.status == 0 {
		r.status = http.StatusOK
	}
	w.WriteHeader(r.status)
	_, _ = w.Write(r.buf.Bytes())
}
