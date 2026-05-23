// Polyfill scrollIntoView for jsdom (not implemented natively)
Element.prototype.scrollIntoView = function () {}
