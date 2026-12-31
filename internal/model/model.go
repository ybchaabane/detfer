package model

type LocationKind string

const (
	Filesystem LocationKind = "filesystem"
	Rclone     LocationKind = "rclone"
)

type Node struct {
	Name, SSH, PublicKey, ProxyJump string
	ForwardAgent                    bool
	Executor                        bool
}
type Location struct {
	Name               string
	Type               LocationKind
	Node, Root, Remote string
}
type LocationRef struct{ Location, Path string }
type Direction string

const (
	Pull  Direction = "pull"
	Push  Direction = "push"
	Local Direction = "local"
)

type Route struct {
	Source      LocationRef `json:"source"`
	Destination LocationRef `json:"destination"`
	Executor    string      `json:"executor"`
	Engine      string      `json:"engine"`
	Direction   Direction   `json:"direction"`
	Relay       bool        `json:"relay"`
}
