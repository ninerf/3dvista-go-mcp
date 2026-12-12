package assets

import _ "embed"

//go:embed schema/schema-2026.json
var Schema2026JSON []byte

//go:embed fonts/Montserrat-Regular.ttf
var MontserratRegularTTF []byte

//go:embed fonts/Montserrat-Bold.ttf
var MontserratBoldTTF []byte

//go:embed runtime/tdv-helper.js
var TDVHelperJS string

//go:embed runtime/skin-3jc.css
var Skin3JCCSS string

//go:embed runtime/skin-3jc.js
var Skin3JCJS string
