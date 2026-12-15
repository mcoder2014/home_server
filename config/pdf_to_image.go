package config

// These settings are loaded only from the service configuration, never from request fields.
type TempFilesConfig struct {
	Enabled        bool   `yaml:"enabled"`
	StorageRoot    string `yaml:"storage_root" json:"-"`
	ChunkBytes     int64  `yaml:"chunk_bytes"`
	UploadTTLHours int    `yaml:"upload_ttl_hours"`
}
type PDFToImageConfig struct {
	Enabled                  bool   `yaml:"enabled"`
	WorkRoot                 string `yaml:"work_root" json:"-"`
	SandboxPath              string `yaml:"sandbox_path" json:"-"`
	ToolsRoot                string `yaml:"tools_root" json:"-"`
	MaxFileBytes             int64  `yaml:"max_file_bytes"`
	MaxPages                 int    `yaml:"max_pages"`
	MaxDPI                   int    `yaml:"max_dpi"`
	MaxImagePixels           int64  `yaml:"max_image_pixels"`
	MaxPNGEdge               int    `yaml:"max_png_edge"`
	RenderWorkers            int    `yaml:"render_workers"`
	PreviewWorkers           int    `yaml:"preview_workers"`
	MaxPendingExportsPerUser int    `yaml:"max_pending_exports_per_user"`
	StallTimeoutSeconds      int    `yaml:"stall_timeout_seconds"`
	SourceTTLSeconds         int    `yaml:"source_ttl_seconds"`
	SourceMaxTTLSeconds      int    `yaml:"source_max_ttl_seconds"`
	ResultTTLSeconds         int    `yaml:"result_ttl_seconds"`
}
