package codec

import (
	"ariadne/ebook-core/internal/plugin"
)

func init() {
	mustRegister("TXT", decodeTXT, nil)
	mustRegister("MD", decodeMD, nil)
	mustRegister("EPUB", decodeEPUB, nil)
	mustRegister("PDF", decodePDF, nil)
	if err := plugin.RegisterResourceExtractor("EPUB", extractEPUBResource); err != nil {
		panic(err)
	}
}

func mustRegister(ext string, decode plugin.DecodeFunc, encode plugin.EncodeFunc) {
	if err := plugin.RegisterFormat(ext, decode, encode); err != nil {
		panic(err)
	}
}
