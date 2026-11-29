package cloud

type StateError struct {
	Message string
}

func (e StateError) Error() string { return e.Message }

func CanStop(s Status) error {
	if s != StatusRunning {
		return StateError{"Only a running machine can be stopped."}
	}
	return nil
}

func CanStart(s Status) error {
	if s != StatusStopped {
		return StateError{"Only a stopped machine can be started."}
	}
	return nil
}
