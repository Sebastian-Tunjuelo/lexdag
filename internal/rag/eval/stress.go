package eval

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

var (
	stressRegions = []string{
		"andina", "sur", "norte", "centro", "pacifico",
		"atlantico", "iberica", "austral", "insular", "metropolitana",
	}

	stressFamilies = []struct {
		prefix  string
		docType string
		title   string
	}{
		{prefix: "anexo-seguridad", docType: "dpa", title: "Anexo Regional de Seguridad Operativa"},
		{prefix: "orden-servicio", docType: "order", title: "Orden de Servicio de Plataforma"},
		{prefix: "anexo-continuidad", docType: "sla", title: "Anexo de Continuidad y Soporte"},
		{prefix: "politica-gobierno", docType: "policy", title: "Política de Gobierno de Registros"},
		{prefix: "adenda-regional", docType: "dpa", title: "Adenda Regional de Tratamiento"},
	}

	stressDomains = []string{
		"gestión de activos internos",
		"soporte de integraciones heredadas",
		"operación de entornos de prueba",
		"administración de catálogos técnicos",
		"monitoreo de métricas de capacidad",
		"supervisión de copias de archivo histórico",
		"coordinación de ventanas operativas",
		"documentación de arquitectura de red",
	}

	stressRoles = []string{
		"coordinador técnico designado",
		"mesa operativa del cliente",
		"equipo de arquitectura de plataforma",
		"responsable interno de continuidad",
		"unidad de control de cambios",
	}
)

// BuildStressCorpus genera de forma determinística un corpus de docCount documentos canónicos (20..50)
// conservando intactos todos los documentos de baseDocs y agregando distractores temáticos cercanos sin PII.
func BuildStressCorpus(baseDocs map[string]*clause.Document, docCount int, seed int64) (map[string]*clause.Document, error) {
	if docCount < MinStressDocs || docCount > MaxStressDocs {
		return nil, fmt.Errorf("eval: docCount (%d) debe estar entre %d y %d", docCount, MinStressDocs, MaxStressDocs)
	}
	if len(baseDocs) > docCount {
		return nil, fmt.Errorf("eval: baseDocs (%d) excede docCount (%d)", len(baseDocs), docCount)
	}

	out := make(map[string]*clause.Document, docCount)
	for k, doc := range baseDocs {
		out[k] = doc
	}

	// Semilla determinística fija mediante PCG.
	s := uint64(seed)                                   // #nosec G115 -- conversión int64 -> uint64 determinística para semilla PRNG
	rng := rand.New(rand.NewPCG(s, s^0x9e3779b97f4a7c15)) // #nosec G404 -- PRNG determinístico para corpus sintético reproducible (no criptográfico)

	extraNeeded := docCount - len(baseDocs)
	for i := 0; i < extraNeeded; i++ {
		fam := stressFamilies[i%len(stressFamilies)]
		region := stressRegions[(i+rng.IntN(len(stressRegions)))%len(stressRegions)]
		docKey := fmt.Sprintf("%s-%s-%02d", fam.prefix, region, i+1)
		for suffix := 1; ; suffix++ {
			if _, exists := out[docKey]; !exists {
				break
			}
			docKey = fmt.Sprintf("%s-ext-%02d-%d", fam.prefix, i+1, suffix)
		}

		domain := stressDomains[rng.IntN(len(stressDomains))]
		role := stressRoles[rng.IntN(len(stressRoles))]
		reviewCycles := 2 + rng.IntN(3)
		retentionMonths := 18 + rng.IntN(6)
		windowLabel := fmt.Sprintf("Q%d", 1+(i%4))

		md := buildStressDocumentMarkdown(docKey, fam.docType, fmt.Sprintf("%s (%s #%02d)", fam.title, region, i+1), domain, role, windowLabel, reviewCycles, retentionMonths)
		doc, err := clause.ParseDocument([]byte(md))
		if err != nil {
			return nil, fmt.Errorf("eval: error al parsear documento de estrés %s: %w", docKey, err)
		}
		if dangling := clause.CheckDanglingRefs(doc); len(dangling) > 0 {
			return nil, fmt.Errorf("eval: documento de estrés %s tiene referencias colgantes: %+v", docKey, dangling)
		}
		out[docKey] = doc
	}

	return out, nil
}

func buildStressDocumentMarkdown(docKey, docType, title, domain, role, windowLabel string, reviewCycles, retentionMonths int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "---\n")
	fmt.Fprintf(&sb, "doc_key: %s\n", docKey)
	fmt.Fprintf(&sb, "title: %s\n", title)
	fmt.Fprintf(&sb, "doc_type: %s\n", docType)
	fmt.Fprintf(&sb, "terms:\n")
	fmt.Fprintf(&sb, "  review_cycles:\n")
	fmt.Fprintf(&sb, "    value: \"%d\"\n", reviewCycles*6)
	fmt.Fprintf(&sb, "    unit: months\n")
	fmt.Fprintf(&sb, "  archive_window_months:\n")
	fmt.Fprintf(&sb, "    value: \"%d\"\n", retentionMonths)
	fmt.Fprintf(&sb, "    unit: months\n")
	fmt.Fprintf(&sb, "---\n")
	fmt.Fprintf(&sb, "Documento sintético derivado de plantillas CC BY 4.0 para pruebas de escala y recuperación RAG en `lexdag` (%s). Sin datos personales.\n\n", windowLabel)

	// 6 cláusulas con distractores temáticos cercanos que evitan generar falsos positivos numéricos con los casos base.
	fmt.Fprintf(&sb, "## 1. Alcance operativo de %s {#alcance-operativo}\n\n", domain)
	fmt.Fprintf(&sb, "Este anexo complementa las condiciones generales aplicables a %s. El %s verificará que los parámetros de configuración se ajusten a la guía técnica vigente y a lo previsto en [Control de cambios](#control-cambios).\n\n", domain, role)

	fmt.Fprintf(&sb, "## 2. Control de cambios y documentación {#control-cambios}\n\n")
	fmt.Fprintf(&sb, "Toda actualización menor relacionada con %s quedará documentada en el registro de versiones internas junto con su identificador técnico, resumen funcional y responsable organizacional sin incluir información reservada de clientes externos.\n\n", domain)

	fmt.Fprintf(&sb, "## 3. Supervisión de accesos y trazabilidad {#supervision-accesos}\n\n")
	fmt.Fprintf(&sb, "El acceso administrativo a las consolas de %s empleará autenticación reforzada y rotación periódica de credenciales de servicio. Los registros de actividad operativa se clasificarán por nivel de criticidad y permanecerán en almacenamiento de consulta histórica.\n\n", domain)

	fmt.Fprintf(&sb, "## 4. Continuidad y pruebas de respaldo {#continuidad-respaldo}\n\n")
	fmt.Fprintf(&sb, "Las pruebas de restauración sobre entornos dedicados a %s se ejecutarán de manera planificada %d veces por ciclo anual. Cada ejercicio producirá un acta técnica resumida con métricas de recuperación y observaciones de mejora.\n\n", domain, reviewCycles)

	fmt.Fprintf(&sb, "## 5. Clasificación de hallazgos y escalamiento {#clasificacion-hallazgos}\n\n")
	fmt.Fprintf(&sb, "Las incidencias rutinarias detectadas sobre %s serán categorizadas por el %s según su impacto operativo interno. Los reportes consolidados incluirán tendencias de estabilidad, acciones correctivas asignadas y estado de cierre verificado.\n\n", domain, role)

	fmt.Fprintf(&sb, "## 6. Revisión de archivo y cumplimiento interno {#revision-archivo}\n\n")
	fmt.Fprintf(&sb, "El %s coordinará la revisión documental de los anexos de %s al cierre del trimestre %s, confirmando la vigencia de las matrices de control, la integridad de las bitácoras agregadas y el alineamiento con las políticas internas de calidad.\n", role, domain, windowLabel)

	return sb.String()
}
