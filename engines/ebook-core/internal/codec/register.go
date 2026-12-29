package codec

import (
	"ariadne/ebook-core/internal/plugin"
)

func init() {
	mustRegister("TXT", decodeTXT, encodeTXT)
	mustRegister("MD", decodeMD, encodeMD)
	mustRegister("EPUB", decodeEPUB, encodeEPUB)
	mustRegister("PDF", decodePDF, nil)
	mustRegister("CBZ", decodeCBZ, nil)
	mustRegister("MOBI", decodeMOBI, nil)
	mustRegister("AZW3", decodeMOBI, nil)
	if err := plugin.RegisterResourceExtractor("EPUB", extractEPUBResource); err != nil {
		panic(err)
	}
	if err := plugin.RegisterResourceExtractor("CBZ", extractCBZResource); err != nil {
		panic(err)
	}
	if err := plugin.RegisterResourceExtractor("MOBI", extractMOBIResource); err != nil {
		panic(err)
	}
	if err := plugin.RegisterResourceExtractor("AZW3", extractMOBIResource); err != nil {
		panic(err)
	}
}

func mustRegister(ext string, decode plugin.DecodeFunc, encode plugin.EncodeFunc) {
	if err := plugin.RegisterFormat(ext, decode, encode); err != nil {
		panic(err)
	}
}
