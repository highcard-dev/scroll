package scroll

type ArtifactType string

const (
	ArtifactTypeRuntimeRoot ArtifactType = "application/vnd.highcard.druid.scroll.config.v1+json"
	ArtifactTypeScrollFs    ArtifactType = "application/vnd.highcard.druid.scroll-fs.config.v1+json"
	ArtifactTypeScrollData  ArtifactType = "application/vnd.highcard.druid.scroll-data.config.v1+json"
	ArtifactTypeScrollMeta  ArtifactType = "application/vnd.highcard.druid.scroll-meta.config.v1+json"
)
