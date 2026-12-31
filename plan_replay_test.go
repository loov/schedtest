package schedtest

func when(bad bool, err error) error {
	if bad {
		return err
	}
	return nil
}
