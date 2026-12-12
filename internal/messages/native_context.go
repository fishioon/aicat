package messages

import "os"

func (c *Channel) nativeContext() (map[string]string, error) {
	if !c.native {
		return nil, nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	result := map[string]string{
		"userHome": userHome,
	}
	addNativeTestContext(result)
	return result, nil
}
