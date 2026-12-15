package gpcm

import (
	"openpak/wfc-common/common"
	"openpak/wfc-common/database"
	"strconv"
	"testing"
)

func encodeGPCM90(cmd byte, data common.MatchCommandData) string {
	raw, ok := common.EncodeMatchCommand(cmd, data)
	if !ok {
		panic("failed to encode match command")
	}
	return "GPCM90vMAT" + string([]byte{cmd}) + common.Base64DwcEncoding.EncodeToString(raw)
}

func makeBMCommand(toPID uint32, msg string) common.GameSpyCommand {
	return common.GameSpyCommand{
		Command:      "bm",
		CommandValue: "1",
		OtherValues: map[string]string{
			"t":   strconv.FormatUint(uint64(toPID), 10),
			"msg": msg,
		},
	}
}

func setupBestieTest(t *testing.T) (*GameSpySession, *GameSpySession, *[]uint32, *[]string) {
	t.Helper()

	origGetSearch := getSearchIDFn
	origCheckResv := checkGPReservationAllowedFn
	origProcResvOK := processGPResvOKFn
	origTellAddr := processGPTellAddrFn
	origIsHost := isGroupHostFn
	origKick := kickPlayerFn
	origSendMsg := sendMessageToSessionFn
	origSendRaw := sendPacket
	origCloseConn := closeConnection

	kicked := []uint32{}
	sentMsgs := []string{}

	getSearchIDFn = func(addr uint64, pid uint32, gen string) uint64 { return 0x00001234 }
	checkGPReservationAllowedFn = func(addr uint64, pid, dest uint32, join byte, gen string) string { return "ok" }
	processGPResvOKFn = func(version int, reservation common.MatchCommandDataReservation, resv common.MatchCommandDataResvOK, addr uint64, pid uint32, destAddr uint64, dest uint32, gen string) bool {
		return true
	}
	processGPTellAddrFn = func(pid uint32, addr uint64, dest uint32, destAddr uint64, gen string) {}
	isGroupHostFn = func(pid, dest uint32, gen string) bool { return false }
	kickPlayerFn = func(profileID uint32, reason string) {
		kicked = append(kicked, profileID)
	}
	sendMessageToSessionFn = func(msgType string, from uint32, session *GameSpySession, msg string) {
		sentMsgs = append(sentMsgs, msg)
	}
	sendPacket = func(serverName string, connIndex uint64, data []byte) error {
		if connIndex == 2 {
			sentMsgs = append(sentMsgs, string(data))
		}
		return nil
	}
	closeConnection = func(serverName string, connIndex uint64) error { return nil }

	sender := &GameSpySession{
		Generation:          "gen-1",
		ConnIndex:           1,
		RemoteAddr:          "198.51.100.1:5000",
		User:                database.User{ProfileId: 1001},
		ModuleName:          "GPCM:1001",
		LoggedIn:            true,
		DeviceAuthenticated: true,
		GameName:            "mariokartwii",
		AuthFriendList:      []uint32{1002},
		RecvStatusFromList:  []uint32{1002},
	}
	dest := &GameSpySession{
		Generation:          "gen-2",
		ConnIndex:           2,
		RemoteAddr:          "198.51.100.2:5000",
		User:                database.User{ProfileId: 1002},
		ModuleName:          "GPCM:1002",
		LoggedIn:            true,
		DeviceAuthenticated: true,
		GameName:            "mariokartwii",
		AuthFriendList:      []uint32{1001},
		RecvStatusFromList:  []uint32{1001},
	}

	mutex.Lock()
	sessions[1001] = sender
	sessions[1002] = dest
	mutex.Unlock()

	t.Cleanup(func() {
		mutex.Lock()
		delete(sessions, 1001)
		delete(sessions, 1002)
		mutex.Unlock()
		getSearchIDFn = origGetSearch
		checkGPReservationAllowedFn = origCheckResv
		processGPResvOKFn = origProcResvOK
		processGPTellAddrFn = origTellAddr
		isGroupHostFn = origIsHost
		kickPlayerFn = origKick
		sendMessageToSessionFn = origSendMsg
		sendPacket = origSendRaw
		closeConnection = origCloseConn
	})

	return sender, dest, &kicked, &sentMsgs
}

func ip32(addr string) uint32 {
	ip, _ := common.IPFormatToInt(addr)
	return uint32(ip)
}

func TestInvertedKickBugFixed(t *testing.T) {
	// Case 1: Sender is restricted -> kick sender (1001), NOT dest (1002).
	sender, dest, kicked, _ := setupBestieTest(t)
	sender.User.Restricted = true
	sender.QR2IP = uint64(ip32("198.51.100.1")) | (uint64(27900) << 32)
	checkGPReservationAllowedFn = func(addr uint64, pid, dest uint32, join byte, gen string) string {
		return "restricted_join"
	}

	msg := encodeGPCM90(common.MatchReservation, common.MatchCommandData{
		Version: 90,
		Command: common.MatchReservation,
		Reservation: &common.MatchCommandDataReservation{
			MatchType:   0,
			HasPublicIP: true,
			PublicIP:    ip32("198.51.100.1"),
			PublicPort:  27900,
			LocalPort:   27900,
		},
	})
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, msg))

	if len(*kicked) != 1 || (*kicked)[0] != 1001 {
		t.Fatalf("expected restricted sender 1001 to be kicked, got %v", *kicked)
	}

	// Case 2: Dest is restricted -> kick dest (1002), NOT sender (1001).
	sender2, dest2, kicked2, _ := setupBestieTest(t)
	dest2.User.Restricted = true
	checkGPReservationAllowedFn = func(addr uint64, pid, dest uint32, join byte, gen string) string {
		return "restricted"
	}
	sender2.bestieMessage(makeBMCommand(dest2.User.ProfileId, msg))
	if len(*kicked2) != 1 || (*kicked2)[0] != 1002 {
		t.Fatalf("expected restricted destination 1002 to be kicked, got %v", *kicked2)
	}
}

func TestUntrustedQR2IPOverwriteBlocked(t *testing.T) {
	sender, dest, _, sent := setupBestieTest(t)
	origQR2 := uint64(ip32("198.51.100.1")) | (uint64(27900) << 32)
	sender.QR2IP = origQR2

	// Spoofed PublicIP (victim 203.0.113.50) must NOT overwrite sender.QR2IP.
	spoofMsg := encodeGPCM90(common.MatchReservation, common.MatchCommandData{
		Version: 90,
		Command: common.MatchReservation,
		Reservation: &common.MatchCommandDataReservation{
			MatchType:   2,
			HasPublicIP: true,
			PublicIP:    ip32("203.0.113.50"),
			PublicPort:  27900,
			LocalPort:   27900,
		},
	})
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, spoofMsg))
	if sender.QR2IP != origQR2 {
		t.Fatalf("spoofed PublicIP overwrote QR2IP: got 0x%x, want 0x%x", sender.QR2IP, origQR2)
	}
	if len(*sent) != 0 {
		t.Fatalf("spoofed reservation was forwarded (%d messages)", len(*sent))
	}

	// Offline destination must also not overwrite sender.QR2IP.
	sender.QR2IP = 0
	dest.LoggedIn = false
	legitMsg := encodeGPCM90(common.MatchReservation, common.MatchCommandData{
		Version: 90,
		Command: common.MatchReservation,
		Reservation: &common.MatchCommandDataReservation{
			MatchType:   2,
			HasPublicIP: true,
			PublicIP:    ip32("198.51.100.1"),
			PublicPort:  27901,
			LocalPort:   27901,
		},
	})
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, legitMsg))
	if sender.QR2IP != 0 {
		t.Fatalf("offline destination still mutated sender.QR2IP: 0x%x", sender.QR2IP)
	}

	// Online destination with matching PublicIP updates QR2IP and forwards.
	dest.LoggedIn = true
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, legitMsg))
	wantQR2 := uint64(ip32("198.51.100.1")) | (uint64(27901) << 32)
	if sender.QR2IP != wantQR2 {
		t.Fatalf("legit reservation did not set QR2IP: got 0x%x, want 0x%x", sender.QR2IP, wantQR2)
	}
	if len(*sent) != 1 {
		t.Fatalf("legit reservation not forwarded, sent=%d", len(*sent))
	}
}

func TestForgedMatchResvOKRejected(t *testing.T) {
	sender, dest, _, sent := setupBestieTest(t)
	dest.QR2IP = uint64(ip32("198.51.100.2")) | (uint64(27900) << 32)

	resvOKCalls := 0
	processGPResvOKFn = func(version int, reservation common.MatchCommandDataReservation, resv common.MatchCommandDataResvOK, addr uint64, pid uint32, destAddr uint64, dest uint32, gen string) bool {
		resvOKCalls++
		return true
	}

	resvOKMsg := encodeGPCM90(common.MatchResvOK, common.MatchCommandData{
		Version: 90,
		Command: common.MatchResvOK,
		ResvOK: &common.MatchCommandDataResvOK{
			ProfileID:  1001,
			PublicIP:   ip32("198.51.100.1"),
			PublicPort: 27900,
			LocalPort:  27900,
			GroupID:    55,
		},
	})

	// No pending reservation from dest -> must drop without panic or forwarding.
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, resvOKMsg))
	if resvOKCalls != 0 || len(*sent) != 0 {
		t.Fatalf("forged MatchResvOK got through: calls=%d sent=%d", resvOKCalls, len(*sent))
	}

	// Valid pending reservation from dest -> must succeed and clear ReservationPID.
	dest.ReservationPID = sender.User.ProfileId
	dest.Reservation = common.MatchCommandData{
		Version:     90,
		Command:     common.MatchReservation,
		Reservation: &common.MatchCommandDataReservation{MatchType: 2},
	}
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, resvOKMsg))
	if resvOKCalls != 1 || len(*sent) != 1 {
		t.Fatalf("valid MatchResvOK failed: calls=%d sent=%d", resvOKCalls, len(*sent))
	}
	if dest.ReservationPID != 0 {
		t.Fatalf("ReservationPID not cleared after MatchResvOK: %d", dest.ReservationPID)
	}
}

func TestHostOnlyTeardownCommandsRestricted(t *testing.T) {
	sender, dest, _, sent := setupBestieTest(t)

	scCloseMsg := encodeGPCM90(common.MatchServerCloseClient, common.MatchCommandData{
		Version:           90,
		Command:           common.MatchServerCloseClient,
		ServerCloseClient: &common.MatchCommandDataServerCloseClient{ProfileIDs: []uint32{1002}},
	})
	suspendMismatchedMsg := encodeGPCM90(common.MatchSuspendMatch, common.MatchCommandData{
		Version: 90,
		Command: common.MatchSuspendMatch,
		SuspendMatch: &common.MatchCommandDataSuspendMatch{
			HostProfileID: 9999,
			IsHostFlag:    1,
			Short:         true,
		},
	})
	suspendMatchingMsg := encodeGPCM90(common.MatchSuspendMatch, common.MatchCommandData{
		Version: 90,
		Command: common.MatchSuspendMatch,
		SuspendMatch: &common.MatchCommandDataSuspendMatch{
			HostProfileID: 1001,
			IsHostFlag:    1,
			Short:         true,
		},
	})

	// Non-host cannot send SC_CLOSE_CL or SUSPEND_MATCH.
	isGroupHostFn = func(pid, dest uint32, gen string) bool { return false }
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, scCloseMsg))
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, suspendMismatchedMsg))
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, suspendMatchingMsg))
	if len(*sent) != 0 {
		t.Fatalf("non-host teardown commands were forwarded: %d", len(*sent))
	}

	// Legitimate participant commands (CLOSE_LINK, CANCEL) remain allowed for non-hosts.
	closeLinkMsg := encodeGPCM90(common.MatchCloseLink, common.MatchCommandData{
		Version: 90,
		Command: common.MatchCloseLink,
		Other:   []byte{0, 0, 0, 0},
	})
	cancelMsg := encodeGPCM90(common.MatchCancel, common.MatchCommandData{
		Version: 90,
		Command: common.MatchCancel,
		Other:   []byte{0, 0, 0, 0},
	})
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, closeLinkMsg))
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, cancelMsg))
	if len(*sent) != 2 {
		t.Fatalf("legitimate participant commands blocked: sent=%d", len(*sent))
	}

	// Host CAN send SC_CLOSE_CL and SUSPEND_MATCH (with matching HostProfileID),
	// but still cannot send SUSPEND_MATCH with mismatched HostProfileID.
	*sent = nil
	isGroupHostFn = func(pid, dest uint32, gen string) bool { return true }
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, suspendMismatchedMsg))
	if len(*sent) != 0 {
		t.Fatalf("SUSPEND_MATCH with mismatched HostProfileID forwarded")
	}
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, scCloseMsg))
	sender.bestieMessage(makeBMCommand(dest.User.ProfileId, suspendMatchingMsg))
	if len(*sent) != 2 {
		t.Fatalf("host teardown commands blocked: sent=%d", len(*sent))
	}
}
