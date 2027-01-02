//go:build http && !swarm

package httpserver

func (*Server) registerSwarmEvalRoute()            {}
func mergeSwarmEvalOpenAPI(map[string]interface{}) {}
