package install

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProjectEntry mirrors a <project .../> record in ~/.VirtualTour/system/projects.xml.
type ProjectEntry struct {
	Name           string `xml:"name,attr" json:"name"`
	CreationDate   string `xml:"creationDate,attr" json:"creation_date"`
	LastAccessDate string `xml:"lastAccessDate,attr" json:"last_access_date"`
	UID            string `xml:"uid,attr" json:"uid"`
	FilePath       string `xml:"filePath,attr" json:"file_path"`
	Folder         string `xml:"folder,attr" json:"folder"`
	Tags           string `xml:"tags,attr" json:"tags"`
	Data           string `xml:"data,attr" json:"data"`
	ResolvedPath   string `xml:"-" json:"resolved_path"`
	Exists         bool   `xml:"-" json:"exists"`
}

type projectsXMLDoc struct {
	XMLName   xml.Name `xml:"application"`
	Component struct {
		Name     string `xml:"name,attr"`
		Projects struct {
			Items []ProjectEntry `xml:"project"`
		} `xml:"projects"`
	} `xml:"component"`
}

// ListRegisteredProjects reads ~/.VirtualTour/system/projects.xml and resolves ${APPSTORAGE} paths.
func (e Environment) ListRegisteredProjects() ([]ProjectEntry, error) {
	if e.ProjectsXML == "" {
		return nil, fmt.Errorf("projects.xml not found")
	}
	b, err := os.ReadFile(e.ProjectsXML)
	if err != nil {
		return nil, err
	}
	var doc projectsXMLDoc
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse projects.xml: %w", err)
	}
	items := doc.Component.Projects.Items
	for i := range items {
		resolved := strings.ReplaceAll(items[i].FilePath, "${APPSTORAGE}", e.LocalStoreDir)
		resolved = filepath.Clean(resolved)
		items[i].ResolvedPath = resolved
		items[i].Exists = fileExists(resolved)
	}
	return items, nil
}

// RegisterProject adds or updates a project in ~/.VirtualTour/system/projects.xml (creating a backup first)
// and optionally stages a copy inside %APPDATA%/tdv.show/Local Store/<uid>/project.vtp so 3DVista's
// "My Tours" dashboard opens it immediately.
func (e Environment) RegisterProject(name, uid, vtpPath string, stageInLocalStore bool) (ProjectEntry, error) {
	if e.ProjectsXML == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ProjectEntry{}, err
		}
		e.ProjectsXML = filepath.Join(home, ".VirtualTour", "system", "projects.xml")
	}

	absVTP, err := filepath.Abs(vtpPath)
	if err != nil {
		return ProjectEntry{}, err
	}
	if !fileExists(absVTP) {
		return ProjectEntry{}, fmt.Errorf("vtp file does not exist: %s", absVTP)
	}

	xmlFilePath := absVTP
	xmlFolder := filepath.Dir(absVTP)
	if stageInLocalStore && e.LocalStoreDir != "" && uid != "" {
		stageDir := filepath.Join(e.LocalStoreDir, uid)
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			return ProjectEntry{}, err
		}
		data, err := os.ReadFile(absVTP)
		if err != nil {
			return ProjectEntry{}, err
		}
		stagedVTP := filepath.Join(stageDir, "project.vtp")
		if err := os.WriteFile(stagedVTP, data, 0o644); err != nil {
			return ProjectEntry{}, err
		}
		xmlFilePath = "${APPSTORAGE}/" + uid + "/project.vtp"
		xmlFolder = "${APPSTORAGE}/" + uid
	}

	var doc projectsXMLDoc
	doc.Component.Name = "projectList"
	if existing, err := os.ReadFile(e.ProjectsXML); err == nil {
		// Backup existing projects.xml before editing
		bak := fmt.Sprintf("%s.bak.%d", e.ProjectsXML, time.Now().Unix())
		_ = os.WriteFile(bak, existing, 0o644)
		_ = xml.Unmarshal(existing, &doc)
		if doc.Component.Name == "" {
			doc.Component.Name = "projectList"
		}
	}

	nowStr := time.Now().Format("Mon Jan 2 15:04:05 MST 2006")
	entry := ProjectEntry{
		Name:           name,
		CreationDate:   nowStr,
		LastAccessDate: nowStr,
		UID:            uid,
		FilePath:       xmlFilePath,
		Folder:         xmlFolder,
		ResolvedPath:   absVTP,
		Exists:         true,
	}

	updated := false
	for i := range doc.Component.Projects.Items {
		if doc.Component.Projects.Items[i].UID == uid && uid != "" {
			entry.CreationDate = doc.Component.Projects.Items[i].CreationDate
			doc.Component.Projects.Items[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		doc.Component.Projects.Items = append(doc.Component.Projects.Items, entry)
	}

	out, err := xml.MarshalIndent(&doc, "", "  ")
	if err != nil {
		return ProjectEntry{}, err
	}
	payload := append([]byte("<?xml version='1.0' encoding='utf-8'?>\n"), out...)
	if err := os.MkdirAll(filepath.Dir(e.ProjectsXML), 0o755); err != nil {
		return ProjectEntry{}, err
	}
	if err := os.WriteFile(e.ProjectsXML, payload, 0o644); err != nil {
		return ProjectEntry{}, err
	}
	return entry, nil
}
