package catalog

import (
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strconv"
)

func (a *Handler) categoryTree(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter := bson.M{}
		if !admin {
			filter["isActive"] = true
		}
		depth := 3
		if raw := c.Query("depth"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 3 {
				bad(c, "Invalid depth")
				return
			}
			depth = n
		}
		filter["level"] = bson.M{"$lte": depth}
		cur, err := a.collection("categories").Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "level", Value: 1}, {Key: "position", Value: 1}}))
		if err != nil {
			internal(c, err)
			return
		}
		defer cur.Close(c.Request.Context())
		nodes := []gin.H{}
		byID := map[string]gin.H{}
		for cur.Next(c.Request.Context()) {
			var row bson.M
			if err = cur.Decode(&row); err != nil {
				internal(c, err)
				return
			}
			node := a.simplePublic("categories", row)
			node["children"] = []gin.H{}
			byID[node["id"].(string)] = node
			nodes = append(nodes, node)
		}
		roots := []gin.H{}
		for _, node := range nodes {
			parent, _ := node["parentId"].(string)
			if p, ok := byID[parent]; ok {
				p["children"] = append(p["children"].([]gin.H), node)
			} else if parent == "" {
				roots = append(roots, node)
			}
		}
		success(c, 200, roots)
	}
}
