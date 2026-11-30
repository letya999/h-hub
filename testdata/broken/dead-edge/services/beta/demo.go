package beta

import alpha "github.com/letya999/h-hub/contracts/alpha/v1"

type cache struct{}

func (cache) Get(alpha.GetReq) {}
func use(c cache) {
	c.Get(alpha.GetReq{})
}
