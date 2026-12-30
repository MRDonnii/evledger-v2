package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestVehicleModel3DUploadZipAndInfoLifecycle(t *testing.T) {
	dir := t.TempDir()
	srv := &Server{uploadsDir: dir}
	admin := &domain.User{ID: "u1", Username: "admin", Role: "admin"}

	// 1. Ingen model endnu -> exists: false (200 OK, ingen 404)
	req := httptest.NewRequest("GET", "/api/v2/vehicles/veh1/model3d", nil)
	req.SetPathValue("id", "veh1")
	rec := httptest.NewRecorder()
	srv.handleGetVehicleModel3D(rec, req, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var info map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info["exists"] != false {
		t.Fatalf("expected exists=false, got %v", info)
	}

	// 2. Upload en .zip fra tesla-model-extractor (indeholder Model3.glb + unreal.json + studio_panorama.png)
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	writeEntry := func(name string, payload []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	fakeGLB := append([]byte("glTF"), make([]byte, 64)...)
	writeEntry("model3_high/Model3_High.glb", fakeGLB)
	writeEntry("model3_high/wheels/Pinwheel.glb", append([]byte("glTF"), make([]byte, 200)...)) // skal ignoreres!
	writeEntry("model3_high/unreal.json", []byte(`{"hidden_nodes":["Beam_Off"],"lights":{"headlights":{"on":["Beam_On"]}}}`))
	writeEntry("model3_high/studio_panorama.png", []byte("\x89PNG\r\n\x1a\n1234567890"))
	_ = zw.Close()

	upReq := httptest.NewRequest("POST", "/api/v2/vehicles/veh1/model3d", bytes.NewReader(zbuf.Bytes()))
	upReq.SetPathValue("id", "veh1")
	upRec := httptest.NewRecorder()
	srv.handleUploadVehicleModel3D(upRec, upReq, admin)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected upload 200, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var upResp map[string]any
	_ = json.Unmarshal(upRec.Body.Bytes(), &upResp)
	if upResp["has_meta"] != true || upResp["has_studio"] != true {
		t.Fatalf("expected has_meta & has_studio true, got %v", upResp)
	}
	if int(upResp["size"].(float64)) != len(fakeGLB) {
		t.Fatalf("expected main car GLB size %d (ignoring wheels/), got %v", len(fakeGLB), upResp["size"])
	}

	// 3. GET info skal nu vise alle tre filer
	getReq := httptest.NewRequest("GET", "/api/v2/vehicles/veh1/model3d", nil)
	getReq.SetPathValue("id", "veh1")
	getRec := httptest.NewRecorder()
	srv.handleGetVehicleModel3D(getRec, getReq, admin)
	_ = json.Unmarshal(getRec.Body.Bytes(), &info)
	if info["exists"] != true || info["has_meta"] != true || info["has_studio"] != true {
		t.Fatalf("expected full model info, got %v", info)
	}

	// 4. DELETE skal rydde alle 3 filer rent op
	delReq := httptest.NewRequest("DELETE", "/api/v2/vehicles/veh1/model3d", nil)
	delReq.SetPathValue("id", "veh1")
	delRec := httptest.NewRecorder()
	srv.handleDeleteVehicleModel3D(delRec, delReq, admin)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected delete 200, got %d", delRec.Code)
	}
	for _, fn := range []string{"veh_veh1.glb", "veh_veh1_meta.json", "veh_veh1_studio.png"} {
		if _, err := os.Stat(filepath.Join(dir, fn)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted", fn)
		}
	}
}

func TestVehicleModel3DBundledFallback(t *testing.T) {
	uploads := t.TempDir()
	bundled := t.TempDir()
	_ = os.WriteFile(filepath.Join(bundled, "model.glb"), append([]byte("glTF"), make([]byte, 32)...), 0o644)
	_ = os.WriteFile(filepath.Join(bundled, "meta.json"), []byte(`{"model":"model3_high"}`), 0o644)
	_ = os.WriteFile(filepath.Join(bundled, "studio.png"), []byte("\x89PNG\r\n\x1a\n1234"), 0o644)

	srv := &Server{uploadsDir: uploads, bundledModel3DDir: bundled}
	admin := &domain.User{ID: "u1", Username: "admin", Role: "admin"}

	req := httptest.NewRequest("GET", "/api/v2/vehicles/veh1/model3d", nil)
	req.SetPathValue("id", "veh1")
	rec := httptest.NewRecorder()
	srv.handleGetVehicleModel3D(rec, req, admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var info map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info["exists"] != true || info["bundled"] != true || info["has_meta"] != true || info["has_studio"] != true {
		t.Fatalf("expected bundled fallback info, got %v", info)
	}

	// Serve bundled file
	fReq := httptest.NewRequest("GET", "/api/v2/assets/default_model3d/model.glb", nil)
	fReq.SetPathValue("file", "model.glb")
	fRec := httptest.NewRecorder()
	srv.handleBundledModel3DFile(fRec, fReq)
	if fRec.Code != http.StatusOK || fRec.Header().Get("Content-Type") != "model/gltf-binary" {
		t.Fatalf("expected 200 model/gltf-binary, got %d %s", fRec.Code, fRec.Header().Get("Content-Type"))
	}
}
