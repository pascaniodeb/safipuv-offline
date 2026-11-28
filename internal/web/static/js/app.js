/* Mejoras mínimas sobre los formularios normales: todo funciona sin este archivo. */
(function () {
  "use strict";

  var botonImprimir = document.querySelector("[data-imprimir]");
  if (botonImprimir) {
    botonImprimir.addEventListener("click", function () {
      window.print();
    });
  }

  // Región → distrito → sector: cada lista muestra solo lo que cuelga de la anterior. Sin este archivo
  // las tres listas completas siguen funcionando: el servidor deduce todo del sector.
  var region = document.getElementById("region");
  var distrito = document.getElementById("distrito");
  var sector = document.getElementById("sector");

  function filtrar(select, atributo, valor) {
    Array.prototype.forEach.call(select.options, function (opcion) {
      var propio = opcion.getAttribute(atributo);
      if (!propio) {
        return;
      }
      var visible = valor === "" || propio === valor;
      opcion.hidden = !visible;
      opcion.disabled = !visible;
      if (!visible && opcion.selected) {
        select.value = "";
      }
    });
  }

  if (region && distrito && sector) {
    var alRegion = function () {
      filtrar(distrito, "data-region", region.value);
      alDistrito();
    };
    var alDistrito = function () {
      filtrar(sector, "data-distrito", distrito.value);
    };
    region.addEventListener("change", alRegion);
    distrito.addEventListener("change", alDistrito);
    filtrar(distrito, "data-region", region.value);
    filtrar(sector, "data-distrito", distrito.value);
  }

  var form = document.getElementById("form-importar");
  if (!form) {
    return;
  }

  var archivo = document.getElementById("archivo");
  var nombre = document.getElementById("nombre-archivo");
  var boton = document.getElementById("boton-importar");

  if (archivo && nombre) {
    archivo.addEventListener("change", function () {
      nombre.textContent = archivo.files && archivo.files.length > 0
        ? archivo.files[0].name
        : "Ningún archivo elegido.";
    });
  }

  form.addEventListener("submit", function () {
    if (boton) {
      boton.disabled = true;
      boton.textContent = "Importando…";
    }
  });
})();
