"""Rebuild synthetic preparation fixtures; requires FontTools >= 4.51.

All outlines/designs below are original test data under this repository's license.
The fourth collection face reuses the repository's existing Go-Regular CFF font.
No installed fonts or downloads are used. Not called by the Go test suite.
"""
from pathlib import Path
from tempfile import TemporaryDirectory
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.feaLib.builder import addOpenTypeFeaturesFromString
from fontTools.designspaceLib import DesignSpaceDocument, AxisDescriptor, SourceDescriptor
from fontTools.ttLib import TTCollection, TTFont
from fontTools.varLib import build
from fontTools.varLib.instancer import instantiateVariableFont

OUT = Path(__file__).resolve().parent
ROOT = OUT.parent.parent


def master(weight, width, family="Fixture Variable"):
    fb = FontBuilder(1000, isTTF=True)
    fb.setupGlyphOrder([".notdef", "space", "A"])
    fb.setupCharacterMap({32: "space", 65: "A"})
    glyphs = {}
    x = round(300 * width / 100 + (weight - 400) / 5)
    y = round(500 + (weight - 400) / 4)
    for name in [".notdef", "space", "A"]:
        pen = TTGlyphPen(None)
        if name == "A":
            pen.moveTo((50, 0))
            pen.lineTo((x, 0))
            pen.lineTo((x, y))
            pen.lineTo((50, y))
            pen.closePath()
        glyphs[name] = pen.glyph()
    fb.setupGlyf(glyphs)
    fb.setupHorizontalMetrics({".notdef": (500, 0), "space": (250, 0), "A": (x + 100, 50)})
    fb.setupHorizontalHeader(ascent=800, descent=-200)
    fb.setupNameTable({"familyName": family, "styleName": "Regular", "uniqueFontIdentifier": family,
                      "fullName": family, "psName": family.replace(" ", ""), "version": "Version 1.0"})
    fb.setupOS2(version=4, usWeightClass=weight, sTypoAscender=800, sTypoDescender=-200,
                usWinAscent=800, usWinDescent=200, fsSelection=0x40)
    fb.setupPost()
    fb.setupMaxp()
    kern = round(20 + (weight - 100) / 20 + (width - 75) / 5)
    addOpenTypeFeaturesFromString(fb.font, f"feature kern {{ pos A A -{kern}; }} kern;")
    fb.font["head"].created = fb.font["head"].modified = 3400000000
    fb.font.recalcTimestamp = False
    return fb.font


with TemporaryDirectory(prefix="fontfind-fixtures-") as temp:
    ds = DesignSpaceDocument()
    for tag, name, minimum, default, maximum in [("wght", "Weight", 100, 400, 900), ("wdth", "Width", 75, 100, 125)]:
        axis = AxisDescriptor()
        axis.tag, axis.name = tag, name
        axis.minimum, axis.default, axis.maximum = minimum, default, maximum
        ds.addAxis(axis)
    for weight in [100, 400, 900]:
        for width in [75, 100, 125]:
            filename = str(Path(temp) / f"master-{weight}-{width}.ttf")
            master(weight, width).save(filename)
            source = SourceDescriptor()
            source.path, source.name = filename, f"master-{weight}-{width}"
            source.familyName, source.styleName = "Fixture Variable", "Regular"
            source.location = {"Weight": weight, "Width": width}
            ds.addSource(source)
    variable, _, _ = build(ds)
    variable.recalcTimestamp = False
    variable.save(OUT / "variable.ttf")
    for filename, axes in [("instance-default.ttf", {"wght": 400, "wdth": 100}),
                           ("instance-700-125.ttf", {"wght": 700, "wdth": 125})]:
        instance = instantiateVariableFont(variable, axes, inplace=False)
        instance.recalcTimestamp = False
        instance.save(OUT / filename)
    collection = TTCollection()
    collection.fonts = [master(400, 100, "Fixture First"), master(700, 125, "Fixture Second"),
                        variable, TTFont(ROOT / "locate/fallbackfont/packaged/Go-Regular.otf", recalcTimestamp=False)]
    collection.save(OUT / "collection.ttc")
