package webui

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"
)

// handleBackup sends a backup for download: a tar.gz with a consistent
// copy of the database, config.yaml, settings.yaml and a manifest.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	archive, err := s.Backups.NewArchive(ctx)
	if err != nil {
		s.Fail(w, r, "/settings?tab=backup", err)
		return
	}
	defer archive.Close()
	if !s.auditDownload(w, r, "") {
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+archive.FileName(s.Renderer.Location())+`"`)
	if err := archive.Write(LongAnswer(w)); err != nil {
		s.Logger.Error("backup failed", "error", err)
		// The browser must not take the part it has for a backup.
		panic(http.ErrAbortHandler)
	}
}

// auditDownload records the download of a backup, which holds password hashes
// and keys, before its first byte. Without the entry there is no download.
func (s *Server) auditDownload(w http.ResponseWriter, r *http.Request, details string) bool {
	err := s.Audit(r.Context(), s.Store.Q(), r, "backup.download", details)
	if err != nil {
		s.ServerError(w, r, err)
	}
	return err == nil
}

// handleBackupSchedule stores the settings of the nightly backup.
func (s *Server) handleBackupSchedule(w http.ResponseWriter, r *http.Request) {
	values := s.Settings.Common()
	values.Backup.Enabled = FormBool(r, "enabled")
	values.Backup.Time = strings.TrimSpace(r.PostFormValue("time"))
	keep, err := FormInt(r, "keep")
	if err != nil {
		s.settingsError(w, r, TabBackup, values, s.saveErrorText(r, err))
		return
	}
	values.Backup.Keep = keep
	if s.saveSettings(w, r, TabBackup, values) {
		Redirect(w, r, "/settings?tab=backup", "saved")
	}
}

// handleBackupFile sends a nightly backup for download.
func (s *Server) handleBackupFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	file, err := s.Backups.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		s.ServerError(w, r, err)
		return
	}
	if !s.auditDownload(w, r, "file="+name) {
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(LongAnswer(w), r, name, info.ModTime(), file)
}

// loadBackups lists the nightly backups and the error of the last one
// (backup tab).
func (s *Server) loadBackups(r *http.Request, data *settingsPage) {
	data.BackupDir = s.Backups.Dir
	files, err := s.Backups.List()
	if err != nil {
		data.BackupListError = err.Error()
	}
	data.BackupFiles = files
	if data.BackupError, err = s.Backups.LastError(r.Context()); err != nil {
		s.Logger.Error("backup status", "error", err)
	}
}
