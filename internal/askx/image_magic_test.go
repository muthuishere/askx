package askx

// magicFor returns a minimal byte string that sniffMIME recognises as mime.
func magicFor(mime string) []byte {
	switch mime {
	case "image/jpeg":
		return []byte("\xff\xd8\xff\xe0 jpeg test")
	case "image/webp":
		return []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")
	case "image/gif":
		return []byte("GIF89a test")
	case "application/pdf":
		return []byte("%PDF-1.4 test")
	}
	return append([]byte("\x89PNG\r\n\x1a\n"), []byte("test")...)
}
