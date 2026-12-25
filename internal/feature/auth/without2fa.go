package featureauth

// AccountsWithout2FA is how many accounts sign in with a password alone: the
// cluster's, or this panel's own.
func (h *Handler) AccountsWithout2FA() (int, error) {
	if mgr := h.getClusterMgr(); mgr != nil {
		if accounts := mgr.GetAccounts(); len(accounts) > 0 {
			n := 0
			for _, a := range accounts {
				if a.TOTPSecret == "" {
					n++
				}
			}
			return n, nil
		}
	}
	var n int
	err := h.DB.QueryRow(`SELECT COUNT(*) FROM admin WHERE COALESCE(totp_secret, '') = ''`).Scan(&n)
	return n, err
}
