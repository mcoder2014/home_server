package accounts

import (
	"github.com/gin-gonic/gin"
	accountservice "github.com/mcoder2014/home_server/domain/service/accounts"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

func getPermissions(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	effects, err := accountservice.UserPermissionEffects(ginfmt.RPCContext(c), id)
	respond(c, effects, err)
}

func getBlogBinding(c *gin.Context) {
	b, err := accountservice.GetBlogBinding(ginfmt.RPCContext(c), c.Param("source"), c.Param("external_id"))
	respond(c, b, err)
}

func putBlogBinding(c *gin.Context) {
	var rev int64
	none := c.Request.Header.Values("If-None-Match")
	if len(none) > 0 {
		if len(none) != 1 || none[0] != "*" || len(c.Request.Header.Values("If-Match")) != 0 {
			respond(c, nil, apperrors.ErrInvalid)
			return
		}
	} else {
		var ok bool
		if rev, ok = revision(c); !ok {
			return
		}
	}
	var input accountservice.BlogBindingInput
	if !bind(c, &input, 16<<10) {
		return
	}
	actor := currentUser(c)
	b, err := accountservice.PutBlogBinding(ginfmt.RPCContext(c), actor.ID, actor.AuthVersion, rev, c.Param("source"), c.Param("external_id"), input)
	respond(c, b, err)
}
