//go:build testcost

package auth

// bcryptCost is bcrypt's minimum. Only scripts/test.sh sets the testcost tag,
// so tests that create many accounts stay fast. Never build the server with it.
const bcryptCost = 4
